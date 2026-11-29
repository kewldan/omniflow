package devicenames

import "testing"

func TestName(t *testing.T) {
	cases := map[string]string{
		// A bare build model, and the same with the manufacturer in front.
		"SM-S938B":         "Galaxy S25 Ultra",
		"samsung SM-S938B": "Galaxy S25 Ultra",
		"sm-s938b":         "Galaxy S25 Ultra",
		// The manufacturer is Xiaomi; the box says POCO or Redmi.
		"Xiaomi 23122PCD1G": "POCO X6 5G",
		"2409BRN2CY":        "Redmi 14C",
		// A model whose listed code repeats the brand.
		"TECNO TECNO CK7n": "TECNO CAMON 20 Pro",
		"Infinix X669D":    "Infinix HOT 30i",
		// A name that does not say who made the device gets the maker.
		"Xiaomi MIBOX4": "Xiaomi MiBox S",
		// Not in the Play list: Huawei, from the hand-checked rows.
		"ADY-LX9":        "HUAWEI Pura 70",
		"HUAWEI FOA-LX9": "HUAWEI nova 11",
		// Already a name: shown as reported.
		"iPhone 15 Pro Max": "",
		"Pixel 9":           "",
		"Redmi Note 8 Pro":  "",
		"Smart TV Pro":      "",
		// Too short to be one device, and a maker that does not sell it.
		"W2":        "",
		"Google W2": "",
		// Unknown and empty.
		"DESKTOP-ABCDEF_x86_64": "",
		"":                      "",
	}
	for reported, want := range cases {
		if got := Name(reported); got != want {
			t.Errorf("Name(%q) = %q, want %q", reported, got, want)
		}
	}
}

// A coincidence of words is not a model: the words in front of a matched code
// have to be its maker.
func TestNameIgnoresForeignPrefix(t *testing.T) {
	for _, reported := range []string{"Acme SM-S938B", "My phone SM-S938B"} {
		if got := Name(reported); got != "" {
			t.Errorf("Name(%q) = %q, want it left alone", reported, got)
		}
	}
}

func TestTableLoads(t *testing.T) {
	if rows := len(table()); rows < 20000 {
		t.Fatalf("the model table has %d rows; the embedded list did not load", rows)
	}
}
