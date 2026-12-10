package main

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestLoginCodesHaveNoSymbolsAndAcceptCommonPasteForms(t *testing.T) {
	shape := regexp.MustCompile(`^[ABCDEFGHJKMNPQRSTUVWXYZ2-9]{10}$`)
	for i := 0; i < 500; i++ {
		if c := newLoginCode(); !shape.MatchString(c) {
			t.Fatalf("code %q is not 10 letters and digits", c)
		}
	}
	for _, typed := range []string{"KM7Q4-XPR9B", "km7q4-xpr9b", "KM7Q4XPR9B", " KM7Q4 XPR9B\n", "km7q4 - xpr9b"} {
		if got := normalizeLoginCode(typed); got != "KM7Q4XPR9B" {
			t.Errorf("normalizeLoginCode(%q) = %q", typed, got)
		}
	}
}

// The code box's form must submit as Verify when Enter is pressed. A browser
// uses the first submit button that belongs to the form, so no other button
// may belong to it ahead of Verify (Resend once did, and Enter sent a new
// code instead of checking the one typed).
func TestEnterInTheCodeBoxVerifiesAndEmailedCodesLogIn(t *testing.T) {
	h := newTestHub(t)
	id := h.exec(`INSERT INTO users (name, email, password, is_admin, created_at, updated_at) VALUES ('em', 'em@example.com', ?, 0, ?, ?)`,
		hashPassword("password-123"), nowDB(), nowDB())
	c := h.client()
	c.get("/login")
	if resp, _ := c.postForm("/login", url.Values{"email": {"em@example.com"}, "password": {"password-123"}}); resp.Header.Get("Location") != "/verify-2fa" {
		t.Fatalf("login step 1: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	_, page := c.get("/verify-2fa")

	start := strings.Index(page, `action="/verify-2fa"`)
	end := strings.Index(page[start:], "</form>")
	if start < 0 || end < 0 {
		t.Fatal("no code form on the page")
	}
	codeForm := page[start : start+end]
	first := ""
	for _, b := range regexp.MustCompile(`(?s)<button[^>]*>.*?</button>`).FindAllString(codeForm, -1) {
		if !strings.Contains(b, " form=") && !strings.Contains(b, `type="button"`) {
			first = b
			break
		}
	}
	if !strings.Contains(first, "Verify") || strings.Contains(codeForm, "formaction=") {
		t.Fatalf("Enter in the code box would not press Verify; first button of the form: %s", first)
	}
	if !strings.Contains(page, `id="resend-code" method="post" action="/verify-2fa/email"`) {
		t.Fatal("the Resend button has no form of its own")
	}

	h.exec(`UPDATE users SET two_factor_code = ? WHERE id = ?`, hashPassword("KM7Q4XPR9B"), id)
	if resp, _ := c.postForm("/verify-2fa", url.Values{"code": {"KM7Q4XPR9C"}}); resp.StatusCode != 422 {
		t.Fatalf("wrong code: %d", resp.StatusCode)
	}
	if resp, _ := c.postForm("/verify-2fa", url.Values{"code": {" km7q4xpr9b\n"}}); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/dashboard" {
		t.Fatalf("right code (pasted, lowercase): %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}
