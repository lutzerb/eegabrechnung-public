package handler

import "testing"

func TestMailSignatureOrDefault(t *testing.T) {
	cases := map[string]string{
		"":                          DefaultMailSignature,
		"   ":                       DefaultMailSignature,
		"Ihr Team der Gemeinschaft": "Ihr Team der Gemeinschaft",
		"  Ihr Vorstand  ":          "Ihr Vorstand",
	}
	for in, want := range cases {
		if got := mailSignatureOrDefault(in); got != want {
			t.Errorf("mailSignatureOrDefault(%q) = %q, want %q", in, got, want)
		}
	}
}
