package main

import (
	"encoding/json"
	"testing"
)

func TestCountryFromBoxTag(t *testing.T) {
	cases := []struct {
		tag  string
		want string
	}{
		{"de_3_example.com", "DE"},
		{"DE_1_host", "DE"},
		{"direct", ""},
		{"p1", ""},
		{"ru_2_x", "RU"},
	}
	for _, c := range cases {
		if got := countryFromBoxTag(c.tag); got != c.want {
			t.Fatalf("%q: got %q want %q", c.tag, got, c.want)
		}
	}
}

func TestPickPreservedSelectorDefault(t *testing.T) {
	tags := []string{"de_1_a", "de_2_b", "fr_1_c"}
	if got := pickPreservedSelectorDefault(tags, boxSelectorPreserve{Tag: "de_2_b"}); got != "de_2_b" {
		t.Fatalf("same tag: %q", got)
	}
	if got := pickPreservedSelectorDefault(tags, boxSelectorPreserve{Tag: "missing", Country: "DE"}); got != "de_1_a" {
		t.Fatalf("country: %q", got)
	}
	if got := pickPreservedSelectorDefault(tags, boxSelectorPreserve{Tag: "missing", Country: "FR"}); got != "fr_1_c" {
		t.Fatalf("fr: %q", got)
	}
}

func TestMergeBoxPreservesDefault(t *testing.T) {
	tpl := []byte(`{"outbounds":[{"type":"selector","tag":"GLOBAL","outbounds":["direct"],"default":"de_2_old"},{"type":"direct","tag":"direct"}],"route":{"final":"GLOBAL"}}`)
	ln1 := "vless://11111111-1111-4111-8111-111111111111@example.com:443?encryption=none&security=reality&sni=www.example.com&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789012345678&sid=a1&type=tcp#de_1_host"
	ln2 := "vless://22222222-2222-4222-8222-222222222222@example2.com:443?encryption=none&security=reality&sni=www.example.com&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789012345678&sid=a2&type=tcp#de_2_host"
	out, err := mergeBoxSingboxJSON(tpl, []string{ln1, ln2}, boxSelectorPreserve{Tag: "de_2_host", Country: "DE"})
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	sel, _ := root["outbounds"].([]any)[0].(map[string]any)
	if sel["default"] != "de_2_host" {
		t.Fatalf("default: %v", sel["default"])
	}
}
