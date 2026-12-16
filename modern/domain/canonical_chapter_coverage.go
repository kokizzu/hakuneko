package domain

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

var (
	canonicalChapterBareNumberPattern = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)\s*$`)
	canonicalChapterVolumePattern     = regexp.MustCompile(`(?i)\bvol(?:ume)?\.?\s*0*(\d+)\b`)
	canonicalChapterPartPattern       = regexp.MustCompile(`(?i)\b(?:part|pt)\.?\s*0*(\d+)(?:\s*(?:of|/)\s*0*(\d+))?\b`)
	canonicalChapterSpecialPattern    = regexp.MustCompile(`(?i)\b(extra|special|side[\s-]?story|bonus|omake|prologue|epilogue|afterword|preview|one[\s-]?shot|oneshot)(?:\s*[.#-]?\s*([0-9]+))?\b`)
)

type canonicalChapterIdentity struct {
	number  string
	volume  string
	part    string
	special string
}

func chapterIdentityForCoverage(title string) (canonicalChapterIdentity, bool) {
	number := fallbackChapterNumber(title)
	if number == "" {
		if match := canonicalChapterBareNumberPattern.FindStringSubmatch(title); len(match) == 2 {
			number = fallbackChapterNumber("Chapter " + match[1])
		}
	}
	if number == "" {
		return canonicalChapterIdentity{}, false
	}
	identity := canonicalChapterIdentity{number: number}
	if match := canonicalChapterVolumePattern.FindStringSubmatch(title); len(match) == 2 {
		identity.volume = normalizeChapterOrdinal(match[1])
	}
	if match := canonicalChapterPartPattern.FindStringSubmatch(title); len(match) > 1 {
		identity.part = normalizeChapterOrdinal(match[1])
		if len(match) > 2 && match[2] != "" {
			identity.part += " of " + normalizeChapterOrdinal(match[2])
		}
	}
	for _, match := range canonicalChapterSpecialPattern.FindAllStringSubmatch(title, -1) {
		if len(match) < 2 {
			continue
		}
		label := NormalizeChapterTitle(match[1])
		if len(match) > 2 && match[2] != "" {
			label += " " + normalizeChapterOrdinal(match[2])
		}
		if identity.special != "" {
			identity.special += ";"
		}
		identity.special += label
	}
	return identity, true
}

// CanonicalChapterNumber returns the parsed chapter number used to compare
// chapter listings from different connectors. It returns an empty string when
// the title has no reliable chapter number.
func CanonicalChapterNumber(title string) string {
	identity, ok := chapterIdentityForCoverage(title)
	if !ok {
		return ""
	}
	return identity.number
}

func normalizeChapterOrdinal(value string) string {
	value = strings.TrimLeft(strings.TrimSpace(value), "0")
	if value == "" {
		return "0"
	}
	return value
}

// SameCanonicalChapterTitle matches exact normalized titles or conservative
// chapter-number identities across connectors with different title formats.
func SameCanonicalChapterTitle(left, right string) bool {
	leftNormalized, rightNormalized := NormalizeChapterTitle(left), NormalizeChapterTitle(right)
	if leftNormalized != "" && leftNormalized == rightNormalized {
		return true
	}
	leftIdentity, leftOK := chapterIdentityForCoverage(left)
	rightIdentity, rightOK := chapterIdentityForCoverage(right)
	if !leftOK || !rightOK || leftIdentity.number != rightIdentity.number || leftIdentity.part != rightIdentity.part || leftIdentity.special != rightIdentity.special {
		return false
	}
	if leftIdentity.volume != "" && rightIdentity.volume != "" && leftIdentity.volume != rightIdentity.volume {
		return false
	}
	return true
}

func coveredByCanonicalChapter(chapter Chapter, language string, coverage []model.CanonicalChapterCoverage) (bool, error) {
	for _, existing := range coverage {
		existingLanguage := normalizeLanguage(existing.Language)
		if existingLanguage == "" {
			existingLanguage = chapterLanguage(existing.Title)
		}
		if existingLanguage == "" || existingLanguage != normalizeLanguage(language) || !SameCanonicalChapterTitle(chapter.Title, existing.Title) {
			continue
		}
		switch existing.State {
		case "queued", "downloading":
			return true, nil
		case "downloaded":
			if existing.Path == "" {
				continue
			}
			if _, err := os.Stat(existing.Path); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return false, fmt.Errorf("stat linked-source archive %q: %w", existing.Path, err)
			}
			pages, err := existingChapterPageCount(existing.Path)
			if err != nil {
				return false, fmt.Errorf("count linked-source archive pages %q: %w", existing.Path, err)
			}
			if pages > 0 {
				return true, nil
			}
		}
	}
	return false, nil
}
