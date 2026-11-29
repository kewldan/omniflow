package accountpg

import (
	"testing"

	"github.com/omniflow/omniflow/internal/remnawave"
)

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

// A build code is listed with the name the phone is sold under; a report that
// is already a name is left as it is.
func TestProjectDevicesNamesTheModel(t *testing.T) {
	code, name := "samsung SM-S938B", "iPhone 15 Pro"
	projected := projectDevices(remnawave.Devices{Devices: []remnawave.Device{
		{HWID: "a", DeviceModel: &code},
		{HWID: "b", DeviceModel: &name},
		{HWID: "c"},
	}})
	if got := projected[0]; got.Name != code || got.ModelName != "Galaxy S25 Ultra" {
		t.Errorf("a build code: name %q, model name %q", got.Name, got.ModelName)
	}
	if got := projected[1]; got.Name != name || got.ModelName != "" {
		t.Errorf("a retail name: name %q, model name %q", got.Name, got.ModelName)
	}
	if got := projected[2]; got.ModelName != "" {
		t.Errorf("no model: model name %q", got.ModelName)
	}
}
