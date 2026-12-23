package model

import "testing"

func TestHashStableAndSensitive(t *testing.T) {
	a := Echo{
		ID:      "e1",
		Content: "hello",
		Layout:  "",
		Tags:    []string{"b", "a"},
		Attachments: []Attachment{
			{SourceFileID: "f2", Name: "b.png", SortOrder: 1},
			{SourceFileID: "f1", Name: "a.png", SortOrder: 0},
		},
	}
	b := a
	b.Tags = []string{"a", "b"}
	b.Layout = "waterfall"
	if a.Hash() != b.Hash() {
		t.Fatal("hash should ignore tag order and default layout")
	}
	b.Content = "changed"
	if a.Hash() == b.Hash() {
		t.Fatal("hash should change when content changes")
	}
}

func TestMapLegacyExtensionType(t *testing.T) {
	cases := map[string]string{
		"MUSIC":      "music",
		"VIDEO":      "video",
		"GITHUBPROJ": "github_project",
		"WEBSITE":    "website",
		"LOCATION":   "location",
		"TWEET":      "tweet",
	}
	for in, want := range cases {
		if got := MapLegacyExtensionType(in); got != want {
			t.Fatalf("%s: got %q want %q", in, got, want)
		}
	}
}

func TestCapsuleIDDeterministic(t *testing.T) {
	a := CapsuleEchoID("0190f3f4-0000-7000-8000-000000000001")
	b := CapsuleEchoID("0190f3f4-0000-7000-8000-000000000001")
	if a != b {
		t.Fatalf("capsule id not stable: %s vs %s", a, b)
	}
	if CapsuleEchoID("other") == a {
		t.Fatal("different source ids should not collide")
	}
	if CapsuleFileID("0190f3f4-0000-7000-8000-000000000001") == a {
		t.Fatal("echo and file capsule ids should differ")
	}
}

func TestCanonicalNextIDs(t *testing.T) {
	raw := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	if got := CanonicalNextEchoID(raw); got != "echo_"+raw {
		t.Fatalf("echo id = %s", got)
	}
	if got := CanonicalNextFileID("file_" + raw); got != "file_"+raw {
		t.Fatalf("file id = %s", got)
	}
	aliases := NextEchoIDAliases("echo_" + raw)
	foundRaw := false
	for _, alias := range aliases {
		if alias == raw {
			foundRaw = true
		}
	}
	if !foundRaw {
		t.Fatalf("aliases = %v", aliases)
	}
}

func TestVisibility(t *testing.T) {
	if (Echo{Private: true}).Visibility() != VisibilityPrivate {
		t.Fatal("private echo")
	}
	if (Echo{}).Visibility() != VisibilityPublic {
		t.Fatal("public echo")
	}
}
