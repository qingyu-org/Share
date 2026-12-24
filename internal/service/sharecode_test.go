package service

import (
	"regexp"
	"strings"
	"testing"
)

func TestCodeGenerateTypePublicConfigAndNormalization(t *testing.T) {
	app := newTaskTestApp(t)

	public := app.Cfg.PublicConfig()
	if got := public["code_generate_type"]; got != "secret" {
		t.Fatalf("default public code_generate_type = %v, want secret", got)
	}
	code, err := app.GenerateCode()
	if err != nil {
		t.Fatalf("GenerateCode(secret): %v", err)
	}
	if !regexp.MustCompile(`^[A-Z0-9]{5}$`).MatchString(code) {
		t.Fatalf("secret code %q is not five uppercase letters/digits", code)
	}
	if normalized, ok := app.NormalizeShareCode("  " + strings.ToLower(code) + " "); !ok || normalized != code {
		t.Fatalf("NormalizeShareCode(%q) = %q, %v; want %q, true", strings.ToLower(code), normalized, ok, code)
	}
	for _, invalid := range []string{"", "ABCD", "ABCDEF", "ABC-E", "ABC E"} {
		if _, ok := app.NormalizeShareCode(invalid); ok {
			t.Fatalf("NormalizeShareCode(%q) accepted invalid secret code", invalid)
		}
	}

	app.Cfg.Replace(map[string]any{"code_generate_type": "num"})
	if got := app.Cfg.CodeGenerateType(); got != "number" {
		t.Fatalf("normalized alias code type = %q, want number", got)
	}
	if got := app.Cfg.PublicConfig()["code_generate_type"]; got != "number" {
		t.Fatalf("public code_generate_type = %v, want number", got)
	}
	numberCode, err := app.GenerateCode()
	if err != nil {
		t.Fatalf("GenerateCode(number): %v", err)
	}
	if !regexp.MustCompile(`^\d{5}$`).MatchString(numberCode) {
		t.Fatalf("number code %q is not five digits", numberCode)
	}
	if normalized, ok := app.NormalizeShareCode(numberCode); !ok || normalized != numberCode {
		t.Fatalf("NormalizeShareCode(%q) = %q, %v; want %q, true", numberCode, normalized, ok, numberCode)
	}
	for _, invalid := range []string{"A2345", "12A45", "1234", "123456"} {
		if _, ok := app.NormalizeShareCode(invalid); ok {
			t.Fatalf("NormalizeShareCode(%q) accepted invalid numeric code", invalid)
		}
	}
}

func TestLegacyThemeSettingsNormalizeToBundledTheme(t *testing.T) {
	settings := newTaskTestApp(t).Cfg
	settings.Replace(map[string]any{
		"themes_select": "themes/2023",
		"themes_choices": []any{
			map[string]any{"name": "2023", "key": "themes/2023"},
		},
	})
	if got := settings.String("themes_select"); got != "themes/2024" {
		t.Fatalf("themes_select = %q, want themes/2024", got)
	}
	choices, ok := settings.Get("themes_choices").([]any)
	if !ok || len(choices) != 1 {
		t.Fatalf("themes_choices = %#v, want one bundled theme", settings.Get("themes_choices"))
	}
	first, _ := choices[0].(map[string]any)
	if first["key"] != "themes/2024" {
		t.Fatalf("bundled theme key = %v, want themes/2024", first["key"])
	}
}
