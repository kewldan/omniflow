// Package devicenames turns the model a VPN client reports into the name the
// device is sold under.
//
// An iPhone says "iPhone 15 Pro". An Android phone says what its build calls
// itself — "SM-S938B", "23122PCD1G", "samsung SM-A546E" — which its owner has
// never seen: they bought a Galaxy S25 Ultra. A device list is where a customer
// has to recognise their own phone among several, so the list says the name.
//
// The names come from the list Google publishes for the Play Store, reduced by
// tools/device-names.py to play.tsv.gz, and from extra.tsv for the makers that
// list ships without (Huawei has had no Play Store since 2019). Nothing here
// guesses: a code that is not listed, or that several makers use for different
// devices, keeps the code.
package devicenames

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"strings"
	"sync"
)

//go:embed play.tsv.gz
var playTable []byte

//go:embed extra.tsv
var extraTable []byte

// entry is one maker's name for a model code.
type entry struct{ brand, name string }

var (
	load   sync.Once
	models map[string][]entry
)

// The table is read on first use: most processes that link this package — the
// worker, the migration tools — never name a device.
func table() map[string][]entry {
	load.Do(func() {
		models = make(map[string][]entry, 24000)
		if reader, err := gzip.NewReader(bytes.NewReader(playTable)); err == nil {
			read(bufio.NewScanner(reader))
		}
		// Read second, so a hand-checked row replaces a listed one.
		read(bufio.NewScanner(bytes.NewReader(extraTable)))
	})
	return models
}

func read(lines *bufio.Scanner) {
	seen := map[string]bool{}
	for lines.Scan() {
		line := lines.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		model := strings.ToLower(fields[0])
		if !seen[model] {
			// The first row of a model in this source drops what an earlier
			// source said about it.
			seen[model] = true
			models[model] = nil
		}
		models[model] = append(models[model], entry{brand: fields[1], name: fields[2]})
	}
}

// Makers that sell one hardware line under several brands. A client reports
// the manufacturer ("Xiaomi 23122PCD1G") while the list files the phone under
// the brand on its box (POCO), so the two are compared by family.
var families = map[string]string{
	"xiaomi": "xiaomi", "redmi": "xiaomi", "poco": "xiaomi",
	"huawei": "huawei", "honor": "huawei",
	"oppo": "oppo", "oneplus": "oppo", "realme": "oppo",
	"vivo": "vivo", "iqoo": "vivo",
	"tecno": "transsion", "infinix": "transsion", "itel": "transsion",
	"lenovo": "lenovo", "motorola": "lenovo",
	"nothing": "nothing", "cmf": "nothing",
	"zte": "zte", "nubia": "zte",
	"lge": "lg", "lg": "lg",
	"tcl": "tcl", "tct": "tcl", "alcatel": "tcl",
}

// Words a manufacturer field carries that name nobody.
var filler = map[string]bool{
	"mobile": true, "mobility": true, "limited": true, "inc": true, "inc.": true,
	"corporation": true, "co.": true, "ltd": true, "ltd.": true, "by": true,
}

func family(word string) string {
	word = strings.ToLower(word)
	if known, ok := families[word]; ok {
		return known
	}
	return word
}

// sameMaker reports whether every word of the reported manufacturer belongs
// to the maker a row is listed under.
func sameMaker(prefix []string, brand string) bool {
	makers := map[string]bool{}
	for _, word := range strings.Fields(brand) {
		makers[family(word)] = true
	}
	named := false
	for _, word := range prefix {
		if filler[strings.ToLower(word)] {
			continue
		}
		if !makers[family(word)] {
			return false
		}
		named = true
	}
	return named
}

// The shortest code translated on its own. "W2" and "VX" are several
// unrelated devices; with the maker in front they are one.
const minBareCode = 4

// Name returns the retail name for a reported model, or "" when the report
// should be shown as it is — it is already a name, or nothing is known.
func Name(reported string) string {
	words := strings.Fields(reported)
	for start := range words {
		rows := table()[strings.ToLower(strings.Join(words[start:], " "))]
		if len(rows) == 0 {
			continue
		}
		prefix := words[:start]
		for _, row := range rows {
			if sameMaker(prefix, row.brand) {
				return display(row)
			}
		}
		// Words in front that are not this row's maker mean the match is a
		// coincidence — "Redmi Note 8 Pro" is not somebody's "Note 8 Pro".
		if start > 0 {
			continue
		}
		if len(rows) == 1 && len(reported) >= minBareCode {
			return display(rows[0])
		}
		return ""
	}
	return ""
}

// First words that already say who made the device.
var selfNaming = map[string]bool{
	"galaxy": true, "iqoo": true, "realme": true, "honor": true, "nubia": true,
	"moto": true, "xperia": true, "redmi": true, "poco": true, "pixel": true,
	"lg": true, "oneplus": true, "oppo": true, "vivo": true, "bravia": true,
}

// How a brand is written when it has to be put in front of a name.
var spelled = map[string]string{
	"lge": "LG", "oppo": "OPPO", "vivo": "vivo", "tct": "TCL", "bqru": "BQ",
	"huawei": "HUAWEI", "tecno": "TECNO", "honor": "HONOR",
}

// display is the listed name with its maker in front when the name alone
// would not say it: "CAMON 20 Pro" is a TECNO, "Galaxy S25 Ultra" needs no help.
func display(row entry) string {
	lower := strings.ToLower(row.name)
	first, _, _ := strings.Cut(lower, " ")
	brand := strings.ToLower(row.brand)
	if selfNaming[first] || strings.Contains(lower, brand) {
		return row.name
	}
	if known, ok := spelled[brand]; ok {
		if strings.Contains(lower, strings.ToLower(known)) {
			return row.name
		}
		return known + " " + row.name
	}
	return row.brand + " " + row.name
}
