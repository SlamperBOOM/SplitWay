package main

import (
	"strings"
	"testing"
)

func TestTranslationTables(t *testing.T) {
	for k, v := range trEN {
		r, ok := trRU[k]
		if !ok {
			t.Errorf("ru lacks %q", k)
		}
		if strings.TrimSpace(v) == "" || strings.TrimSpace(r) == "" && ok {
			t.Errorf("%q is empty", k)
		}
		if strings.Count(v, "%s") != strings.Count(r, "%s") {
			t.Errorf("%q: placeholders differ: %q / %q", k, v, r)
		}
	}
	for k := range trRU {
		if _, ok := trEN[k]; !ok {
			t.Errorf("en lacks %q", k)
		}
	}
}

func TestUILang(t *testing.T) {
	if uiLang("ru") != "ru" || uiLang("en") != "en" {
		t.Fatal("explicit choice ignored")
	}
	if l := uiLang("system"); l != "en" && l != "ru" {
		t.Fatalf("system gave %q", l)
	}
	if errText("ru", "AUTH_FAILED", "bad password") == "bad password" || errText("en", "AUTH_FAILED", "bad password") != "bad password" {
		t.Fatal("errText")
	}
	if errText("ru", "SOMETHING_NEW", "as is") != "as is" {
		t.Fatal("unknown code must keep the service message")
	}
}
