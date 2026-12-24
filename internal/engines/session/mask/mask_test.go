package mask

import "testing"

func TestSecrets(t *testing.T) {
	long := "abcdefghij0123456789"
	for text, want := range map[string]string{
		"Incorrect API key provided: sk-proj-" + long + ".":    "Incorrect API key provided: " + Hidden + ".",
		"Authorization: Bearer " + long:                        "Authorization: Bearer " + Hidden,
		"password=hunter2 and more":                            "password=" + Hidden + " and more",
		`{"api_key": "two words", "a": 1}`:                     `{"api_key": ` + Hidden + `, "a": 1}`,
		"https://me:secretword@example.org/x":                  "https://me:" + Hidden + "@example.org/x",
		"https://example.org/?key=" + long + "&a=1":            "https://example.org/?key=" + Hidden + "&a=1",
		"token ghp_" + long:                                    "token " + Hidden,
		"-----BEGIN RSA PRIVATE KEY-----\nabc\ndef":            Hidden,
		"max_tokens: 4096 is too much; the basic settings are": "max_tokens: 4096 is too much; the basic settings are",
		"The token has ended. Use basic authentication.":       "The token has ended. Use basic authentication.",
	} {
		if got := Secrets(text); got != want {
			t.Errorf("%q\nbecame %q\nand not %q", text, got, want)
		}
	}
}
