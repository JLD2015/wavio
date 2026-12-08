package jcs

import "testing"

func TestCanonicalize(t *testing.T) {
	cases := map[string]string{
		`{"b":1,"a":[true,null,"x"]}`: `{"a":[true,null,"x"],"b":1}`,
		`{"numbers":[333333333.33333329,1E30,4.50,2e-3,0.000000000000000000000000001]}`: `{"numbers":[333333333.3333333,1e+30,4.5,0.002,1e-27]}`,
		`{"string":"\u20ac$\u000F\u000aA'\u0042\u0022\u005c\\\"\/"}`:                    `{"string":"€$\u000f\nA'B\"\\\\\"/"}`,
		`{"\u20ac":1,"\r":2,"1":3,"\u0080":4,"\ud83d\ude00":5,"\ufb33":6}`:              "{\"\\r\":2,\"1\":3,\"\u0080\":4,\"\u20ac\":1,\"\U0001F600\":5,\"\ufb33\":6}",
		`{"html":"<a>&"}`: `{"html":"<a>&"}`,
	}
	for in, want := range cases {
		got, err := Canonicalize([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestDigestStable(t *testing.T) {
	a, _ := Digest(map[string]any{"x": "1", "y": 2})
	b, _ := Digest(map[string]any{"y": 2, "x": "1"})
	if a != b || a[:8] != "sha-256=" {
		t.Fatal(a, b)
	}
}
