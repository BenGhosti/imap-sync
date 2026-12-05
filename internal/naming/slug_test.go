package naming

import (
	"strings"
	"testing"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"INBOX":            "inbox",
		"User@Example.com": "user-example-com",
		"Sent Items":       "sent-items",
		"Entwürfe":         "entw-rfe",
		"---":              "item",
		"  A / B  ":        "a-b",
		"a_very_long_folder_name_that_is_way_too_long_for_a_directory_slug": "a-very-long-folder-name-that-is-way-too-long-for-a-directory",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Slugify(strings.Repeat("x", 100)); len(got) > 60 {
		t.Errorf("slug too long: %d", len(got))
	}
}
