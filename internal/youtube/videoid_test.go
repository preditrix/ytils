package youtube

import "testing"

func TestParseVideoID(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{id, id, true},
		{"https://www.youtube.com/watch?v=" + id, id, true},
		{"https://youtu.be/" + id, id, true},
		{"https://www.youtube.com/shorts/" + id, id, true},
		{"https://www.youtube.com/embed/" + id + "?rel=0", id, true},
		{"www.youtube.com/watch?v=" + id + "&t=42s", id, true},
		{"https://m.youtube.com/watch?v=" + id, id, true},
		{"", "", false},
		{"not a video", "", false},
		{"https://example.com/watch?v=" + id, "", false},
		{"tooshort", "", false},
	}
	for _, c := range cases {
		got, ok := ParseVideoID(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("ParseVideoID(%q) = (%q,%v), expected (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}
