// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// redactedErrorMax bounds a reported error message. Mirrors the 512-byte cap
// already applied to upload response bodies before they are reported.
const redactedErrorMax = 512

// signedURLQueryRe matches the query string of any URL embedded in an error
// message. For a signed upload that query carries the signature — a
// time-limited write credential for the object — so it must never leave the
// host inside telemetry.
//
// DELIBERATELY NOT ANCHORED, and it must stay that way. Static analysis flags
// unanchored hostname patterns because an unanchored regex is unsafe when it
// *validates* a URL in a security decision — an attacker embeds the trusted
// host in a longer string and slips past the check. This regex makes no such
// decision: it is a redaction sweep over free-form error text, and the URL it
// must find is always mid-string. net/http renders a failed request as
//
//	Put "https://host/obj?X-Goog-Signature=…": dial tcp …: connection refused
//
// so anchoring with ^/$ matches nothing, silently disables redaction, and ships
// the signature to the platform — the exact leak this file exists to stop.
// TestRedactError_RedactsURLMidMessage is the regression test for that.
var signedURLQueryRe = regexp.MustCompile(`(https?://[^\s"?]*)\?[^\s"]*`)

// RedactError renders err for reporting to the platform with any URL removed.
//
// Transport errors from net/http arrive wrapped in *url.Error, which embeds the
// full request URL — and for a signed upload that URL's query string contains
// the signature granting write access to the object. Reporting it verbatim
// would copy a credential into error telemetry.
//
// Dropping the URL costs nothing diagnostically: the upload session id and
// asset MRN are already reported alongside as tags, and they identify the
// request far better than a single-use URL does.
//
// The result is truncated to redactedErrorMax bytes.
func RedactError(err error) string {
	if err == nil {
		return ""
	}

	var msg string
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		// Keep the operation and the underlying cause, drop the URL entirely.
		msg = fmt.Sprintf("%s: %v", urlErr.Op, urlErr.Err)
	} else {
		msg = err.Error()
	}

	// Belt and braces: an error that is not a *url.Error can still have had a
	// URL formatted into it by an intermediate layer.
	msg = signedURLQueryRe.ReplaceAllString(msg, "$1?<redacted>")

	if len(msg) > redactedErrorMax {
		msg = msg[:redactedErrorMax] + "…"
	}
	return msg
}

// withoutURLQuery removes the query string from the URL of the *url.Error in
// err, so the error can be shown in a report or a log. The type and the cause of
// the error stay as they are.
func withoutURLQuery(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		urlErr.URL, _, _ = strings.Cut(urlErr.URL, "?")
	}
	return err
}

var (
	storageErrorCodeRe    = regexp.MustCompile(`<Code>\s*([^<]*?)\s*</Code>`)
	storageErrorMessageRe = regexp.MustCompile(`<Message>\s*([^<]*?)\s*</Message>`)
	queryRe               = regexp.MustCompile(`\?[^\s"'<>]*`)
	signatureParamRe      = regexp.MustCompile(`(?i)\b((?:x-(?:goog|amz)-[a-z-]+|signature|sig)["']?\s*[=:]\s*)[^\s&<>]+`)
)

// SummarizeErrorBody renders the body of a storage service's error response for
// reporting to the platform. Of the XML document that storage services answer
// with it keeps the error code and message: other elements, such as the
// StringToSign of a signature mismatch, repeat parts of the signed request. Of
// any other text it drops query strings and signature parameters.
func SummarizeErrorBody(body string) string {
	if code := storageErrorCodeRe.FindStringSubmatch(body); code != nil {
		msg := storageErrorMessageRe.FindStringSubmatch(body)
		body = code[1]
		if msg != nil {
			body += ": " + msg[1]
		}
	}
	body = queryRe.ReplaceAllString(body, "?<redacted>")
	return signatureParamRe.ReplaceAllString(body, "$1<redacted>")
}
