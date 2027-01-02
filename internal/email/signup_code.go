package email

import (
	_ "embed"
	"fmt"
	"html"
	"strings"
)

//go:embed signup_code.html
var signupCodeHTML string

// SignupCode builds the sign-up code email. It contains nothing the person typed, so the
// form can't be used to send someone else a message of the submitter's choosing. The images
// and links point at baseURL, where web/public/email is served.
func SignupCode(to, code, baseURL string) Message {
	const (
		expiry = "It expires in 10 minutes."
		ignore = "If you didn't try to sign up for Receipt Club, you can ignore this email."
	)
	subject := code + " is your Receipt Club verification code"
	// Not html/template: it drops the comments that keep web fonts away from Outlook.
	page := strings.NewReplacer(
		"{{.Subject}}", html.EscapeString(subject),
		"{{.Code}}", html.EscapeString(code),
		"{{.Expiry}}", html.EscapeString(expiry),
		"{{.Ignore}}", html.EscapeString(ignore),
		"{{.BaseURL}}", html.EscapeString(strings.TrimRight(baseURL, "/")),
	).Replace(signupCodeHTML)
	return Message{
		To:      to,
		Subject: subject,
		Text:    fmt.Sprintf("Your Receipt Club verification code is %s\n\n%s\n\n%s\n", code, expiry, ignore),
		HTML:    page,
	}
}
