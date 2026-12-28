// Parse raw email into email struct with text/plain, text/html and attachments
// based on https://github.com/kirabou/parseMIMEemail.go
package emailparser

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

type Attachments struct {
	Mimetype string `json:"mimetype"`
	Filename string `json:"filename"`
	Data     []byte `json:"data"`
}
type Email struct {
	From        string        `json:"from"`
	OrigTo      string        `json:"origto"`
	To          string        `json:"to"`
	CC          string        `json:"cc"`
	BCC         string        `json:"bcc"`
	Subject     string        `json:"subject"`
	Date        string        `json:"date"`
	ContentType string        `json:"contenttype"`
	BodyText    string        `json:"bodytext"`
	BodyHtml    string        `json:"bodyhtml"`
	Attachments []Attachments `json:"attachments"`
	Error       string        `json:"_"`
}

// Parse reads a raw MIME message into a new Email on each call.
func Parse(inp []byte) *Email {
	var eml Email

	reader := bytes.NewReader(inp)
	m, err := mail.ReadMessage(reader)
	if err != nil {
		eml.Error = err.Error()
		return &eml
	}

	// Display only the main headers of the message
	dec := new(mime.WordDecoder)

	eml.From, err = dec.DecodeHeader(m.Header.Get("From"))
	if err != nil {
		eml.Error = err.Error()
	}
	eml.To, err = dec.DecodeHeader(m.Header.Get("To"))
	if err != nil {
		eml.Error = err.Error()
	}
	eml.OrigTo, _ = dec.DecodeHeader(m.Header.Get("X-Forwarded-To"))
	if eml.OrigTo == "" {
		eml.OrigTo, _ = dec.DecodeHeader(m.Header.Get("X-Original-To"))
	}
	eml.CC, _ = dec.DecodeHeader(m.Header.Get("Cc"))
	eml.BCC, _ = dec.DecodeHeader(m.Header.Get("Bcc"))
	eml.Subject, err = dec.DecodeHeader(m.Header.Get("Subject"))
	if err != nil {
		eml.Error = err.Error()
	}
	eml.Date = m.Header.Get("Date")
	eml.ContentType = m.Header.Get("Content-Type")

	mediaType, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		eml.Error = err.Error()
		return &eml
	}

	if strings.HasPrefix(mediaType, "multipart/") {
		// Handle multipart MIME messages
		eml.parsePart(m.Body, params["boundary"], 1)
	} else {
		// Handle single-part MIME messages
		eml.handleSinglePart(m.Body, mediaType, m.Header)
	}

	// ONLY extract from HTML if text/plain was not found
	if eml.BodyText == "" {
		fmt.Printf("BodyText empty, trying to extract from HTML...\n")

		updatedEml, i := ExtractBodyFromHtmlAttachment(eml)
		eml = *updatedEml

		if i > 0 {
			// Remove the attachment that was used for body extraction
			eml.Attachments[i] = eml.Attachments[len(eml.Attachments)-1]
			eml.Attachments = eml.Attachments[:len(eml.Attachments)-1]
		}
	} else {
		fmt.Printf("BodyText exists (%d chars), skipping HTML extraction\n", len(eml.BodyText))
	}

	return &eml
}

// Some mail clients sends email with empty body, and the body itself comes as an HTML attachment.
// Check for length of email.bodyText, and if empty you can extract the body from one of the attachments.
// attachmentID is optional. If not set, function will search for the first attachment of content type HTML
// and extract the email from there.
// Function returns a new email and the attachment that was used to extract body (so you can discard it
// if you wish). If no attachment used it will return -1
func ExtractBodyFromHtmlAttachment(eml Email, attachmentID ...int) (*Email, int) {

	// If BodyText already exists, don't overwrite it
	if len(eml.BodyText) > 0 {
		fmt.Printf("**************************BodyText already exists, not overwriting\n")
		return &eml, -1
	}

	// Check if BodyHtml has content (from text/html MIME part)
	if len(eml.BodyHtml) > 0 {
		eml.BodyText = HtmlToText(eml.BodyHtml)
		fmt.Printf("**************************eml.BodyText from BodyHtml: %s\n", eml.BodyText)
		return &eml, -1
	}

	// Look for HTML attachment
	for i := 0; i < len(eml.Attachments); i++ {
		if eml.Attachments[i].Mimetype == "text/html" {
			eml.BodyText = HtmlToText(string(eml.Attachments[i].Data))
			eml.BodyHtml = string(eml.Attachments[i].Data)
			fmt.Printf("**************************eml.BodyText from HTML attachment: %s\n", eml.BodyText)
			return &eml, i
		}
	}

	// No text found anywhere
	return &eml, -1
}

func fromISO88591(inp string) (string, error) {
	enc, name, ok := charset.DetermineEncoding([]byte(inp), "")
	fmt.Printf("%+v\n%+v\n%+v", enc, name, ok)

	r, err := charset.NewReaderLabel(name, strings.NewReader(inp))
	if err != nil {
		return "", err
	}
	buf, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

func htmlToTextOld(inp string) (bodyText string) {

	domDocTest := html.NewTokenizer(strings.NewReader(inp))
	previousStartTokenTest := domDocTest.Token()

loopDomTest:
	for {
		tt := domDocTest.Next()
		switch {
		case tt == html.ErrorToken:
			break loopDomTest // End of the document,  done
		case tt == html.StartTagToken:
			previousStartTokenTest = domDocTest.Token()
		case tt == html.TextToken:
			if previousStartTokenTest.Data == "script" || previousStartTokenTest.Data == "style" {
				continue
			}
			TxtContent := strings.TrimSpace(html.UnescapeString(string(domDocTest.Text())))
			if len(TxtContent) > 0 {
				bodyText = fmt.Sprintf("%s\n%s", bodyText, TxtContent)
			}
		}
	}

	// fmt.Printf("ORIG: %s", bodyText)
	// bodyText, _ = fromISO88591(bodyText)

	return (bodyText)

}

func HtmlToText(inp string) string {
	// Do NOT call DecodeQuotedPrintable here - the HTML has already been QP-decoded
	// by writePart/handleSinglePart. Running it again corrupts URLs containing =XX
	// sequences (e.g. =26 → &, =ed → garbage).
	// Do NOT call DecodeHTMLEntities either - the HTML parser handles entity decoding.
	doc, err := html.Parse(strings.NewReader(inp))
	if err != nil {
		return htmlToTextTokenizer(inp)
	}

	var result strings.Builder
	extractText(doc, &result)
	return strings.TrimSpace(result.String())
}

func extractText(n *html.Node, result *strings.Builder) {
	if n.Type == html.TextNode {
		text := strings.TrimSpace(n.Data)
		if text != "" {
			result.WriteString(text)
			result.WriteString(" ")
		}
		return
	}

	if n.Type == html.ElementNode {
		switch n.Data {
		case "script", "style", "head":
			// Skip these elements entirely
			return
		case "a":
			// Handle links specially
			handleLink(n, result)
			return
		case "br", "p", "div", "h1", "h2", "h3", "h4", "h5", "h6",
			"ul", "ol", "li", "blockquote", "pre":
			// Add line breaks for block elements. List items (li/ul/ol) are
			// included because HTML mail commonly lays out one field per <li>
			// (e.g. Geocaching's "Name: / Created by: / Type:" notification
			// body); without this every item collapses onto a single line.
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				extractText(c, result)
			}
			result.WriteString("\n")
			return
		}
	}

	// Process all child nodes
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		extractText(c, result)
	}
}

func handleLink(n *html.Node, result *strings.Builder) {
	// Extract href attribute
	var href string
	for _, attr := range n.Attr {
		if attr.Key == "href" {
			href = attr.Val
			break
		}
	}

	// Extract link text
	var linkText strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		extractText(c, &linkText)
	}

	text := strings.TrimSpace(linkText.String())

	text = cleanURL(text)

	if text == "" {
		text = href // Use URL as text if no text content
	}

	if href != "" {
		// Format: "link text (URL)" or just "link text" if URL is same as text
		if href != text && !strings.Contains(text, href) {
			result.WriteString(fmt.Sprintf("%s %s", text, href))
		} else {
			result.WriteString(text)
		}
	} else {
		result.WriteString(text)
	}
	result.WriteString(" ")
}

func cleanURLsInText(text string) string {
	fmt.Printf("DEBUG: cleanURLsInText called with text length: %d\n", len(text))

	urlRegex := regexp.MustCompile(`<?https?://[^\s<>]+>?`)

	matches := urlRegex.FindAllString(text, -1)
	fmt.Printf("DEBUG: Found %d URLs\n", len(matches))

	result := urlRegex.ReplaceAllStringFunc(text, func(match string) string {
		fmt.Printf("DEBUG: Processing URL: %s\n", match)
		cleaned := cleanURL(match)
		if cleaned != match {
			fmt.Printf("DEBUG: URL cleaned: %s → %s\n", match, cleaned)
		}
		return cleaned
	})

	return result
}

func cleanURL(rawURL string) string {
	original := rawURL

	// Strip angle brackets
	rawURL = strings.Trim(rawURL, "<>")
	rawURL = strings.TrimSpace(rawURL)

	// Only decode HTML entities if present
	if strings.Contains(rawURL, "&amp;") || strings.Contains(rawURL, "&lt;") ||
		strings.Contains(rawURL, "&gt;") || strings.Contains(rawURL, "&quot;") {
		before := rawURL
		rawURL = DecodeHTMLEntities(rawURL)
		fmt.Printf("HTML entity decode: %s → %s\n", before, rawURL)
	}

	// Only fix corruption patterns if they exist
	if strings.Contains(rawURL, "query$") || strings.Contains(rawURL, "api$") {
		before := rawURL
		rawURL = strings.ReplaceAll(rawURL, "query$", "query=")
		rawURL = strings.ReplaceAll(rawURL, "api$", "api=")
		fmt.Printf("Corruption fix: %s → %s\n", before, rawURL)
	}

	// Log if anything changed
	if original != rawURL {
		fmt.Printf("URL cleaned: %s → %s\n", original, rawURL)
	}

	return rawURL
}

// Alternative approach using tokenizer with better state tracking
func htmlToTextTokenizer(inp string) string {

	fmt.Println("Choosing htmlToTextTokenizer")
	// Do NOT decode QP or HTML entities here - already handled upstream
	tokenizer := html.NewTokenizer(strings.NewReader(inp))

	var result strings.Builder
	var tagStack []string

	for {
		tokenType := tokenizer.Next()

		switch tokenType {
		case html.ErrorToken:
			return strings.TrimSpace(result.String())

		case html.StartTagToken:
			token := tokenizer.Token()
			tagStack = append(tagStack, token.Data)

			// Handle link tags
			if token.Data == "a" {
				for _, attr := range token.Attr {
					if attr.Key == "href" {
						// Store href for later use
						tagStack[len(tagStack)-1] = "a:" + attr.Val
						break
					}
				}
			}

			// Add line breaks for block elements
			if isBlockElement(token.Data) {
				result.WriteString("\n")
			}

		case html.EndTagToken:
			token := tokenizer.Token()
			if len(tagStack) > 0 {
				lastTag := tagStack[len(tagStack)-1]
				if strings.HasPrefix(lastTag, "a:") {
					// This was a link with href
					href := strings.TrimPrefix(lastTag, "a:")
					if href != "" {
						result.WriteString(fmt.Sprintf(" (%s)", href))
					}
				}
				tagStack = tagStack[:len(tagStack)-1]
			}

			// Add line breaks for block elements
			if isBlockElement(token.Data) {
				result.WriteString("\n")
			}

		case html.TextToken:
			// Skip text inside script/style tags
			if len(tagStack) > 0 {
				currentTag := tagStack[len(tagStack)-1]
				if strings.HasPrefix(currentTag, "script") ||
					strings.HasPrefix(currentTag, "style") ||
					strings.HasPrefix(currentTag, "head") {
					continue
				}
			}

			text := strings.TrimSpace(html.UnescapeString(string(tokenizer.Text())))
			if text != "" {
				result.WriteString(text)
				result.WriteString(" ")
			}
		}
	}
}

// DecodeQuotedPrintable handles quoted-printable encoding (=XX format)
func DecodeQuotedPrintable(input string) string {
	// Handle soft line breaks (= at end of line)
	input = regexp.MustCompile(`=\r?\n`).ReplaceAllString(input, "")

	reader := quotedprintable.NewReader(strings.NewReader(input))
	decoded, err := io.ReadAll(reader)
	if err != nil {
		// If decoding fails, return original
		return input
	}
	return string(decoded)
}

// DecodeHTMLEntities handles both named (&amp;) and numeric (&#39;, &#x27;) HTML entities
func DecodeHTMLEntities(input string) string {
	// First handle numeric entities (&#39; and &#x27;)
	numericEntityRegex := regexp.MustCompile(`&#(\d+);`)
	input = numericEntityRegex.ReplaceAllStringFunc(input, func(match string) string {
		numStr := match[2 : len(match)-1] // Remove &#  and ;
		if num, err := strconv.Atoi(numStr); err == nil {
			return string(rune(num))
		}
		return match
	})

	// Handle hexadecimal numeric entities (&#x27;)
	hexEntityRegex := regexp.MustCompile(`&#x([0-9a-fA-F]+);`)
	input = hexEntityRegex.ReplaceAllStringFunc(input, func(match string) string {
		hexStr := match[3 : len(match)-1] // Remove &#x and ;
		if num, err := strconv.ParseInt(hexStr, 16, 32); err == nil {
			return string(rune(num))
		}
		return match
	})

	// Use html.UnescapeString for named entities (&amp;, &lt;, etc.)
	return html.UnescapeString(input)
}

func isBlockElement(tag string) bool {
	blockElements := map[string]bool{
		"p": true, "div": true, "br": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"ul": true, "ol": true, "li": true,
		"table": true, "tr": true, "td": true, "th": true,
		"blockquote": true, "pre": true,
	}
	return blockElements[tag]
}

// BuildFileName builds a file name for a MIME part, using information extracted from
// the part itself, as well as a radix and an index given as parameters.
func buildFileName(part *multipart.Part, radix string, index int) (filename string) {

	// 1st try to get the true file name if there is one in Content-Disposition
	filename = part.FileName()
	if len(filename) > 0 {
		return
	}

	// If no defaut filename defined, try to build one of the following format :
	// "radix-index.ext" where extension is comuputed from the Content-Type of the part
	mediaType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err == nil {
		mime_type, e := mime.ExtensionsByType(mediaType)
		if e == nil {
			return fmt.Sprintf("%s-%d%s", radix, index, mime_type[0])
		}
	}
	return
}

// WitePart decodes the data of MIME part and writes it to the file filename.
func (eml *Email) writePart(part *multipart.Part, filename string, mediaType string) {

	// Read the data for this MIME part
	part_data, err := io.ReadAll(part)
	if err != nil {
		eml.Error = err.Error()
		return
	}

	content_transfer_encoding := strings.ToUpper(part.Header.Get("Content-Transfer-Encoding"))

	var decoded_content []byte

	switch {

	case strings.Compare(content_transfer_encoding, "BASE64") == 0:

		decoded_content, err = base64.StdEncoding.DecodeString(string(part_data))
		if err != nil {
			eml.Error += fmt.Sprintf("BASE64 decode warning: %s\n", err.Error())
		}
		// if err != nil {
		// 	eml.Error = err.Error()
		// } else {
		// 	// ioutil.WriteFile(filename, decoded_content, 0644)
		// 	var atch Attachments
		// 	atch.Filename = filename
		// 	atch.Mimetype = mediaType
		// 	atch.Data = decoded_content
		// 	eml.Attachments = append(eml.Attachments, atch)
		// }

	case strings.Compare(content_transfer_encoding, "QUOTED-PRINTABLE") == 0:
		decoded_content, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(part_data)))
		if err != nil {
			eml.Error += fmt.Sprintf("QUOTED-PRINTABLE decode warning: %s\n", err.Error())
		}
		// else {
		// 	// ioutil.WriteFile(filename, decoded_content, 0644)
		// 	var atch Attachments
		// 	atch.Filename = filename
		// 	atch.Mimetype = mediaType
		// 	atch.Data = decoded_content
		// 	eml.Attachments = append(eml.Attachments, atch)
		// }

	default:
		// ioutil.WriteFile(filename, part_data, 0644)
		decoded_content = part_data
		if (mediaType == "text/plain" || mediaType == "text/html") && isLikelyBase64(part_data) {
			if testDecoded, testErr := base64.StdEncoding.DecodeString(string(part_data)); testErr == nil {
				decoded_content = testDecoded
			}
		}
	}

	var atch Attachments
	atch.Filename = filename
	atch.Mimetype = mediaType
	atch.Data = decoded_content
	eml.Attachments = append(eml.Attachments, atch)

	if mediaType == "text/plain" {
		eml.BodyText = cleanURLsInText(string(decoded_content))
	} else if mediaType == "text/html" {
		eml.BodyHtml = string(decoded_content)
	}
}

// ParsePart parses the MIME part from mime_data, each part being separated by
// boundary. If one of the part read is itself a multipart MIME part, the
// function calls itself to recursively parse all the parts. The parts read
// are decoded and written to separate files, named uppon their Content-Descrption
// (or boundary if no Content-Description available) with the appropriate
// file extension. Index is incremented at each recursive level and is used in
// building the filename where the part is written, as to ensure all filenames
// are distinct.
func (eml *Email) parsePart(mime_data io.Reader, boundary string, index int) {

	// Instantiate a new io.Reader dedicated to MIME multipart parsing
	// using multipart.NewReader()
	reader := multipart.NewReader(mime_data, boundary)
	if reader == nil {
		return
	}

	// Go through each of the MIME part of the message Body with NextPart(),
	// and read the content of the MIME part with ioutil.ReadAll()
	for {

		new_part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			eml.Error = err.Error()
			break
		}

		mediaType, params, err := mime.ParseMediaType(new_part.Header.Get("Content-Type"))

		if err == nil && strings.HasPrefix(mediaType, "multipart/") {
			eml.parsePart(new_part, params["boundary"], index+1)
		} else {
			filename := buildFileName(new_part, boundary, 1)
			eml.writePart(new_part, filename, mediaType)
		}
	}
}

func isLikelyBase64(data []byte) bool {
	// Convert to string for easier checking
	str := string(data)

	// Remove whitespace and newlines
	str = strings.ReplaceAll(str, " ", "")
	str = strings.ReplaceAll(str, "\n", "")
	str = strings.ReplaceAll(str, "\r", "")
	str = strings.ReplaceAll(str, "\t", "")

	// Check if empty after cleanup
	if len(str) == 0 {
		return false
	}

	// Base64 strings should be divisible by 4 (with padding)
	if len(str)%4 != 0 {
		return false
	}

	// Check if all characters are valid base64 characters
	base64Regex := regexp.MustCompile(`^[A-Za-z0-9+/]*={0,2}$`)
	if !base64Regex.MatchString(str) {
		return false
	}

	// Additional heuristic: base64 encoded text usually has a good mix of characters
	// and is typically longer than the original (due to encoding overhead)
	if len(str) < 4 {
		return false
	}

	// Try to decode and see if it produces readable text
	decoded, err := base64.StdEncoding.DecodeString(str)
	if err != nil {
		return false
	}

	// Check if decoded content looks like text (has printable characters)
	printableCount := 0
	for _, b := range decoded {
		if b >= 32 && b <= 126 || b == '\n' || b == '\r' || b == '\t' {
			printableCount++
		}
	}

	// If more than 80% of characters are printable, it's likely text that was base64 encoded
	return float64(printableCount)/float64(len(decoded)) > 0.8
}

func (eml *Email) handleSinglePart(body io.Reader, mediaType string, header mail.Header) {
	// Read the entire body
	bodyData, err := io.ReadAll(body)
	if err != nil {
		eml.Error = err.Error()
		return
	}

	// Get the content transfer encoding
	contentTransferEncoding := strings.ToUpper(header.Get("Content-Transfer-Encoding"))

	var decodedContent []byte

	switch contentTransferEncoding {
	case "BASE64":
		// Remove any whitespace/newlines from base64 content
		cleanedBody := strings.ReplaceAll(string(bodyData), "\n", "")
		cleanedBody = strings.ReplaceAll(cleanedBody, "\r", "")
		cleanedBody = strings.ReplaceAll(cleanedBody, " ", "")

		decodedContent, err = base64.StdEncoding.DecodeString(cleanedBody)
		if err != nil {
			eml.Error = fmt.Sprintf("Base64 decode error: %v", err)
			return
		}

	case "QUOTED-PRINTABLE":
		decodedContent, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(bodyData)))
		if err != nil {
			eml.Error = fmt.Sprintf("Quoted-printable decode error: %v", err)
			return
		}

	case "7BIT", "8BIT", "BINARY", "":
		// No encoding or simple encodings
		decodedContent = bodyData

	default:
		// Unknown encoding, treat as-is
		decodedContent = bodyData
	}

	// Store the decoded content based on media type
	switch {
	case strings.HasPrefix(mediaType, "text/plain"):
		eml.BodyText = cleanURLsInText(string(decodedContent))

	case strings.HasPrefix(mediaType, "text/html"):
		eml.BodyHtml = string(decodedContent)
		// Also convert HTML to text for BodyText
		eml.BodyText = HtmlToText(string(decodedContent))

	default:
		// For other content types, treat as attachment
		filename := fmt.Sprintf("attachment.%s", getExtensionFromMediaType(mediaType))
		var atch Attachments
		atch.Filename = filename
		atch.Mimetype = mediaType
		atch.Data = decodedContent
		eml.Attachments = append(eml.Attachments, atch)
	}
}

// Helper function to get file extension from media type
func getExtensionFromMediaType(mediaType string) string {
	extensions, err := mime.ExtensionsByType(mediaType)
	if err == nil && len(extensions) > 0 {
		return extensions[0][1:] // Remove the leading dot
	}

	// Fallback for common types
	switch mediaType {
	case "text/plain":
		return "txt"
	case "text/html":
		return "html"
	case "application/pdf":
		return "pdf"
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	default:
		return "bin"
	}
}
