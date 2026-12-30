// Package words picks the program's language: the first of the Windows
// display languages that Omarchy has too.
package words

import (
	"encoding/json"
	"io/fs"
	"maps"
	"strings"
)

// Pick returns the catalog that suits a list of language tags, most wanted
// first, or English.
func Pick(tags []string, has func(code string) bool) string {
	for _, tag := range tags {
		parts := strings.Split(strings.ReplaceAll(tag, "_", "-"), "-")
		code, rest := strings.ToLower(parts[0]), "-"+strings.ToUpper(strings.Join(parts[1:], "-"))+"-"
		in := func(places ...string) bool {
			for _, p := range places {
				if strings.Contains(rest, "-"+p+"-") {
					return true
				}
			}
			return false
		}
		switch code {
		case "es":
			code = "es-MX" // Omarchy's Spanish
		case "nb", "nn":
			code = "no"
		case "tl":
			code = "fil"
		case "pt":
			if in("BR") {
				code = "pt-BR"
			}
		case "zh":
			if in("HANT", "TW", "HK", "MO") && !in("HANS") {
				code = "zh-TW"
			} else {
				code = "zh-CN"
			}
		}
		if has(code) {
			return code
		}
	}
	return "en"
}

// Load reads the catalog for the tags. English fills what a translation lacks.
func Load(catalogs fs.FS, tags []string) (string, map[string]string, error) {
	code := Pick(tags, func(code string) bool {
		_, err := fs.Stat(catalogs, code+".json")
		return err == nil
	})
	words := map[string]string{}
	for _, name := range []string{"en", code} {
		raw, err := fs.ReadFile(catalogs, name+".json")
		if err != nil {
			return "", nil, err
		}
		own := map[string]string{}
		if err := json.Unmarshal(raw, &own); err != nil {
			return "", nil, err
		}
		maps.Copy(words, own)
	}
	return code, words, nil
}
