package eleconf

import "testing"

func TestCanonicalNumber(t *testing.T) {
	cases := map[string]string{
		"0":                      "0",
		"-0":                     "0",
		"0.000":                  "0",
		"1":                      "1",
		"1.0":                    "1",
		"10e-1":                  "1",
		"100":                    "100",
		"1e2":                    "100",
		"-2.50":                  "-2.5",
		"0.5":                    "0.5",
		"5E-1":                   "0.5",
		"0.001":                  "0.001",
		"12345678901234567891":   "12345678901234567891",
		"1e400":                  "1e400",
		"1.5e+400":               "1.5e400",
		"-1e-400":                "-1e-400",
		"1e99999999999999999999": "1e99999999999999999999",
	}

	for in, want := range cases {
		got, err := canonicalNumber(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)

			continue
		}

		if got != want {
			t.Errorf("%s: expected %s, got %s", in, want, got)
		}
	}
}

func TestCanonicalJSON_ExactNumbers(t *testing.T) {
	got, err := canonicalJSON([]byte(
		`{"id": 12345678901234567891, "big": 1e400, "same": [1.0, 10e-1]}`))
	if err != nil {
		t.Fatal(err)
	}

	want := `{"big":1e400,"id":12345678901234567891,"same":[1,1]}`
	if got != want {
		t.Errorf("expected %s, got %s", want, got)
	}
}
