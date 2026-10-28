package domain

import "testing"

func TestMarktpartnerPrefix(t *testing.T) {
	want := map[string]string{"EEG": "RC", "GEA": "GC", "BEG": "CC", "P2P": "PP", "EVA": "SC"}
	for typ, prefix := range want {
		got, ok := MarktpartnerPrefix(typ)
		if !ok || got != prefix {
			t.Errorf("MarktpartnerPrefix(%q) = %q, %v; want %q", typ, got, ok, prefix)
		}
	}
	if ValidGemeinschaftTyp("XX") || ValidGemeinschaftTyp("") {
		t.Error("unknown type must be invalid")
	}
}

func TestAllowsMultiNetzbetreiber(t *testing.T) {
	for typ, want := range map[string]bool{"EEG": false, "GEA": false, "": false, "BEG": true, "P2P": true, "EVA": true} {
		if got := AllowsMultiNetzbetreiber(typ); got != want {
			t.Errorf("AllowsMultiNetzbetreiber(%q) = %v, want %v", typ, got, want)
		}
	}
}

func TestShareTypeFor(t *testing.T) {
	cases := []struct{ typ, override, want string }{
		{GemeinschaftEEG, "", "RC_R"},
		{GemeinschaftEEG, "RC_L", "RC_L"},
		{GemeinschaftEEG, "RC_R", "RC_R"},
		{GemeinschaftEEG, "CC", "RC_R"}, // invalid override ignored
		{GemeinschaftGEA, "", "GC"},
		{GemeinschaftGEA, "RC_L", "GC"}, // override only for EEG
		{GemeinschaftBEG, "", "CC"},
		{GemeinschaftP2P, "", "GC"},
		{GemeinschaftEVA, "", "GC"},
		{"", "", "GC"},
	}
	for _, c := range cases {
		if got := ShareTypeFor(c.typ, c.override); got != c.want {
			t.Errorf("ShareTypeFor(%q, %q) = %q, want %q", c.typ, c.override, got, c.want)
		}
	}
}

func TestValidShareTypeOverride(t *testing.T) {
	if !ValidShareTypeOverride(GemeinschaftGEA, "") || !ValidShareTypeOverride(GemeinschaftEEG, "RC_L") {
		t.Error("empty always valid, RC_L valid for EEG")
	}
	if ValidShareTypeOverride(GemeinschaftGEA, "RC_L") || ValidShareTypeOverride(GemeinschaftEEG, "GC") {
		t.Error("RC_L only for EEG, GC never an override")
	}
}
