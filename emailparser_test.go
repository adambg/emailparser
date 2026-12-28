package emailparser

import (
	"strings"
	"testing"
)

var demoEmail = `From me@company.com  Tue Nov 14 21:49:33 2023
Return-Path: <me@company.com>
Received: from mail.someserver.com (mail.someserver.com [1.2.3.4])
        by copmany (Postfix) with ESMTPS id 344115AAE
        for <someone@othercompany.com>; Tue, 14 Nov 2023 21:49:33 +0000 (UTC)
Received: by mail-yb1-f182.google.com with SMTP id 3f1490d57ef6-da0359751dbso221233276.1
        for <someone@othercompany.com>; Tue, 14 Nov 2023 13:49:33 -0800 (PST)
MIME-Version: 1.0
From: Adam Ben-Gur <me@company.com>
Date: Tue, 14 Nov 2023 23:49:20 +0200
Message-ID: <CADa7U0EgMuL_34CWh5AJ48mvPStqvUA1PQfiOD+NmUfVUW5z2w@mail.company.com>
Subject: Test email
To: someone@othercompany.com
Content-Type: multipart/alternative; boundary="000000000000f79b3c060a23c2fc"

--000000000000f79b3c060a23c2fc
Content-Type: text/plain; charset="UTF-8"

This is a test

--000000000000f79b3c060a23c2fc
Content-Type: text/html; charset="UTF-8"

<div dir="ltr">This is a test</div>

--000000000000f79b3c060a23c2fc--`

func TestParse(t *testing.T) {
	// var emlObject email
	emlObject := Parse([]byte(demoEmail))

	// fmt.Printf("From: %s", emlObject.From)
	// fmt.Printf("To: %s", emlObject.To)
	// fmt.Printf("Subject: %s", emlObject.Subject)
	// fmt.Printf("Date: %s", emlObject.Date)
	// fmt.Printf("BodyHtml: %s", emlObject.BodyHtml)
	// fmt.Printf("BodyText: %s", emlObject.BodyText)
	// fmt.Printf("ContentType: %s", emlObject.ContentType)
	// fmt.Printf("Attchments: %d", len(emlObject.Attachments))

	if emlObject.Error != "" {
		t.Errorf("TestParse got error %+v", emlObject.Error)
	}
}

// HTML mail (e.g. Geocaching notifications) lays out one field per <li>.
// HtmlToText must keep each item on its own line, not collapse the list.
func TestHtmlToTextListItemsOnSeparateLines(t *testing.T) {
	html := `<p>A new geocache was just published:</p>
<ul>
<li><strong>Name:</strong> <a href="https://coord.info/GCBXFVT">Kaplnka (GCBXFVT)</a></li>
<li><strong>Created by:</strong> max1m8</li>
<li><strong>Type:</strong> Multi-cache</li>
</ul>`

	got := HtmlToText(html)

	for _, want := range []string{"Name:", "Created by:", "Type:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in output:\n%s", want, got)
		}
	}
	if strings.Contains(got, "max1m8 Type:") {
		t.Errorf("list items collapsed onto one line:\n%s", got)
	}
	nameLine := lineContaining(got, "Name:")
	if strings.Contains(nameLine, "Created by:") {
		t.Errorf("Name and Created by on same line: %q", nameLine)
	}
}

func lineContaining(s, sub string) string {
	for _, ln := range strings.Split(s, "\n") {
		if strings.Contains(ln, sub) {
			return ln
		}
	}
	return ""
}

func TestParseKeepsEarlierMessages(t *testing.T) {
	first := Parse([]byte("Subject: one\r\nContent-Type: text/plain\r\n\r\nFirst body"))
	second := Parse([]byte("Subject: two\r\n" +
		"Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
		"--outer\r\nContent-Type: multipart/alternative; boundary=inner\r\n\r\n" +
		"--inner\r\nContent-Type: text/plain\r\n\r\nSecond body\r\n" +
		"--inner--\r\n--outer--\r\n"))
	if bad := Parse([]byte("invalid header")); bad.Error == "" {
		t.Fatal("expected a parse error")
	}

	if first.Error != "" || first.Subject != "one" || first.BodyText != "First body" {
		t.Errorf("first message changed: %+v", first)
	}
	if second.Error != "" || second.Subject != "two" || second.BodyText != "Second body" {
		t.Errorf("multipart message changed: %+v", second)
	}
}

func TestParseConcurrent(t *testing.T) {
	for _, subject := range []string{"one", "two", "three"} {
		t.Run(subject, func(t *testing.T) {
			t.Parallel()
			msg := Parse([]byte("Subject: " + subject + "\r\nContent-Type: text/plain\r\n\r\nBody " + subject))
			if msg.Error != "" || msg.Subject != subject || msg.BodyText != "Body "+subject {
				t.Errorf("unexpected message for %q: %+v", subject, msg)
			}
		})
	}
}

func TestError(t *testing.T) {
	// var emlObject email
	emlObject := Parse([]byte("some string that does not represent raw email"))

	if emlObject.Error == "" {
		t.Errorf("TestError resulted with no error although it should have")
	}
}
