package words

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const folder = "../../ui/i18n"

// The languages of Omarchy 4.6.3, from its default/i18n/locales.json. Its
// installer refuses any other.
const omarchys = "ar bg bn ca cs da de el en es-MX et fa fi fil fr ga he hi hr hu id is it ja ko lt lv ms nl no pl pt pt-BR ro ru si sk sl sr sv sw ta th tr uk ur uz vi zh-CN zh-TW"

func read(t *testing.T, code string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(folder, code+".json"))
	if err != nil {
		t.Fatal(err)
	}
	words := map[string]string{}
	if err := json.Unmarshal(raw, &words); err != nil {
		t.Fatal(code, err)
	}
	return words
}

func TestEveryOmarchyLanguageIsComplete(t *testing.T) {
	english := read(t, "en")
	for _, code := range strings.Fields(omarchys) {
		words := read(t, code)
		if len(words) != len(english) {
			t.Errorf("%s has %d strings, not %d", code, len(words), len(english))
		}
		for key, text := range english {
			if strings.TrimSpace(words[key]) == "" || strings.Count(words[key], "{n}") != strings.Count(text, "{n}") {
				t.Errorf("%s: %s is %q", code, key, words[key])
			}
		}
	}
	if files, _ := filepath.Glob(folder + "/*.json"); len(files) != len(strings.Fields(omarchys)) {
		t.Errorf("%d catalogs", len(files))
	}
}

func TestPick(t *testing.T) {
	has := func(code string) bool { return strings.Contains(" "+omarchys+" ", " "+code+" ") }
	for tags, want := range map[string]string{
		"es-CL": "es-MX", "es-ES": "es-MX", "de-AT": "de", "pt-BR": "pt-BR", "pt-PT": "pt", "nb-NO": "no", "nn-NO": "no",
		"zh-CN": "zh-CN", "zh-TW": "zh-TW", "zh-HK": "zh-TW", "zh-Hant-MO": "zh-TW", "zh-Hans-HK": "zh-CN", "sr-Latn-RS": "sr", "uz-Latn-UZ": "uz",
		"fil-PH": "fil", "en-GB": "en", "eu-ES es-ES": "es-MX", "eu-ES": "en", "": "en", "es-MX": "es-MX",
	} {
		if got := Pick(strings.Fields(tags), has); got != want {
			t.Errorf("%s: got %s, want %s", tags, got, want)
		}
	}
}

func TestLoad(t *testing.T) {
	code, words, err := Load(os.DirFS(folder), []string{"es-CL"})
	if err != nil || code != "es-MX" || words["cancel"] != "Cancelar" {
		t.Fatal(code, words["cancel"], err)
	}
}
