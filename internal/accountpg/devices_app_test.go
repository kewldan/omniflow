package accountpg

import "testing"

func TestClientApp(t *testing.T) {
	cases := map[string]string{
		"Happ/4.12.0/ios/2606121423535":                      "Happ 4.12.0",
		"INCY/3.9.9/android Dalvik/2.1.0":                    "INCY 3.9.9",
		"INCY/2.6.5/ios CFNetwork/3896.200.61 Darwin/27.2.0": "INCY 2.6.5",
		"v2raytun/android":                                   "v2raytun",
		"Happ":                                               "Happ",
		"":                                                   "",
		"  ":                                                 "",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)":            "",
		"(compatible; something)/1.0":                          "",
		"a-name-far-too-long-to-be-the-name-of-any-client/1.0": "",
	}
	for agent, want := range cases {
		if got := clientApp(agent); got != want {
			t.Errorf("clientApp(%q) = %q, want %q", agent, got, want)
		}
	}
}
