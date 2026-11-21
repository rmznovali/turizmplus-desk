package stringutil

import "testing"

func TestHTML2Instagram(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"bold", `<p>Hello <b>there</b> friend</p>`, "Hello there friend"},
		{"heading", `<h2>Title</h2><p>Body</p>`, "Title\n\nBody"},
		{"link", `<p>See <a href="https://x.com/v">villa</a></p>`, "See villa (https://x.com/v)"},
		{"list", `<ul><li>one</li><li>two</li></ul>`, "- one\n- two"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTML2Instagram(tc.in); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}
