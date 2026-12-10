package main

import (
	"regexp"
	"testing"
)

func TestLoginCodesHaveNoSymbolsAndAcceptCommonPasteForms(t *testing.T) {
	shape := regexp.MustCompile(`^[ABCDEFGHJKMNPQRSTUVWXYZ2-9]{5}-[ABCDEFGHJKMNPQRSTUVWXYZ2-9]{5}$`)
	for i := 0; i < 500; i++ {
		if c := newLoginCode(); !shape.MatchString(c) {
			t.Fatalf("code %q is not two groups of letters and digits", c)
		}
	}
	for _, typed := range []string{"KM7Q4-XPR9B", "km7q4-xpr9b", "KM7Q4XPR9B", " KM7Q4 XPR9B\n", "km7q4 - xpr9b"} {
		if got := normalizeLoginCode(typed); got != "KM7Q4XPR9B" {
			t.Errorf("normalizeLoginCode(%q) = %q", typed, got)
		}
	}
}
