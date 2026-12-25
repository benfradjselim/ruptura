package audit

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Languages of the first page.
const (
	LangEnglish = "en"
	LangFrench  = "fr"
)

//go:embed firstpage.yaml
var phraseFile []byte

// phraseBook holds the plain words of the first page.
type phraseBook struct {
	// Problems maps a failure mode or card to its words in each language.
	Problems map[string]map[string]string `yaml:"problems"`
	// Texts maps a fixed English sentence to its French.
	Texts map[string]string `yaml:"texts"`
	// Patterns are English sentences with values, and their French.
	Patterns [][2]string `yaml:"patterns"`

	compiled []*regexp.Regexp
}

// phrases is read once. The file is part of the binary, so an error in it is a
// build error that the tests catch.
var phrases = mustPhrases(phraseFile)

func mustPhrases(data []byte) phraseBook {
	var book phraseBook
	if err := yaml.Unmarshal(data, &book); err != nil {
		panic(fmt.Sprintf("firstpage.yaml: %v", err))
	}
	for _, p := range book.Patterns {
		book.compiled = append(book.compiled, regexp.MustCompile("^(?:"+p[0]+")$"))
	}
	return book
}

func problemKey(card string) string { return strings.ReplaceAll(card, "-", "_") }

// problemText says what is wrong in plain words. A card without words of its
// own is shown by its name.
func problemText(lang, card string) string {
	key := problemKey(card)
	if text := phrases.Problems[key][lang]; text != "" {
		return text
	}
	return strings.ReplaceAll(key, "_", " ")
}

// translate gives a sentence of the report in the language. One it does not
// know stays in English rather than being lost.
func translate(lang, text string) string {
	if lang != LangFrench {
		return text
	}
	if french, ok := phrases.Texts[text]; ok {
		return french
	}
	for i, re := range phrases.compiled {
		groups := re.FindStringSubmatch(text)
		if groups == nil {
			continue
		}
		out := phrases.Patterns[i][1]
		// From the last group, so that $1 does not match the start of $10.
		for n := len(groups) - 1; n > 0; n-- {
			value := groups[n]
			if value != text {
				value = translate(lang, value)
			}
			out = strings.ReplaceAll(out, fmt.Sprintf("$%d", n), value)
		}
		return out
	}
	return text
}
