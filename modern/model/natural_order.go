package model

import (
	"strings"
	"unicode/utf8"

	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterCollationUtf8("NATURALNOCASE", compareNaturalNoCase)
	sqlite.MustRegisterCollationUtf8("CHAPTERNATURALNOCASE", compareChapterNaturalNoCase)
}

func compareChapterNaturalNoCase(left, right string) int {
	leftNumber, leftFound := extractChapterNumber(left)
	rightNumber, rightFound := extractChapterNumber(right)
	if leftFound && rightFound {
		if comparison := compareChapterNumbers(leftNumber, rightNumber); comparison != 0 {
			return comparison
		}
	}
	return compareNaturalNoCase(left, right)
}

func extractChapterNumber(title string) (string, bool) {
	for index := 0; index+1 < len(title); index++ {
		if index > 0 && asciiAlphaNumeric(title[index-1]) {
			continue
		}
		position := 0
		switch {
		case hasASCIIPrefix(title, index, "chapter"):
			position = index + len("chapter")
		case hasASCIIPrefix(title, index, "episode"):
			position = index + len("episode")
		case hasASCIIPrefix(title, index, "ch"):
			position = index + len("ch")
		case hasASCIIPrefix(title, index, "ep"):
			position = index + len("ep")
		default:
			continue
		}
		if position < len(title) && title[position] == '.' {
			position++
		}
		for position < len(title) && isASCIIWhitespace(title[position]) {
			position++
		}
		numberStart := position
		for position < len(title) && asciiDigit(title[position]) {
			position++
		}
		if position == numberStart {
			continue
		}
		if position+1 < len(title) && title[position] == '.' && asciiDigit(title[position+1]) {
			position += 2
			for position < len(title) && asciiDigit(title[position]) {
				position++
			}
		}
		return title[numberStart:position], true
	}
	return "", false
}

func hasASCIIPrefix(text string, position int, prefix string) bool {
	if position+len(prefix) > len(text) {
		return false
	}
	for index := range prefix {
		if asciiLower(text[position+index]) != prefix[index] {
			return false
		}
	}
	return true
}

func asciiLower(value byte) byte {
	if value >= 'A' && value <= 'Z' {
		return value + ('a' - 'A')
	}
	return value
}

func asciiAlphaNumeric(value byte) bool {
	value = asciiLower(value)
	return (value >= 'a' && value <= 'z') || asciiDigit(value)
}

func asciiDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func isASCIIWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\n' || value == '\r'
}

func compareChapterNumbers(left, right string) int {
	leftInteger, leftFraction := left, ""
	rightInteger, rightFraction := right, ""
	if dot := strings.IndexByte(left, '.'); dot >= 0 {
		leftInteger, leftFraction = left[:dot], strings.TrimRight(left[dot+1:], "0")
	}
	if dot := strings.IndexByte(right, '.'); dot >= 0 {
		rightInteger, rightFraction = right[:dot], strings.TrimRight(right[dot+1:], "0")
	}
	if comparison := compareDigitStrings(leftInteger, rightInteger); comparison != 0 {
		return comparison
	}
	width := max(len(leftFraction), len(rightFraction))
	for index := range width {
		leftDigit, rightDigit := byte('0'), byte('0')
		if index < len(leftFraction) {
			leftDigit = leftFraction[index]
		}
		if index < len(rightFraction) {
			rightDigit = rightFraction[index]
		}
		if leftDigit < rightDigit {
			return -1
		}
		if leftDigit > rightDigit {
			return 1
		}
	}
	return 0
}

// CompareChapterTitles orders chapter labels using the same natural numeric
// ordering as the CHAPTERNATURALNOCASE SQLite collation.
func CompareChapterTitles(left, right string) int {
	leftNumber, leftFound := extractChapterNumber(left)
	rightNumber, rightFound := extractChapterNumber(right)
	if leftFound && rightFound {
		if comparison := compareChapterNumbers(leftNumber, rightNumber); comparison != 0 {
			return comparison
		}
	}
	return compareNaturalNoCase(left, right)
}

func compareDigitStrings(left, right string) int {
	left = strings.TrimLeft(left, "0")
	right = strings.TrimLeft(right, "0")
	if left == "" {
		left = "0"
	}
	if right == "" {
		right = "0"
	}
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	return strings.Compare(left, right)
}

func compareNaturalNoCase(left, right string) int {
	left = strings.ToLower(left)
	right = strings.ToLower(right)
	for leftIndex, rightIndex := 0, 0; leftIndex < len(left) && rightIndex < len(right); {
		leftDigit := left[leftIndex] >= '0' && left[leftIndex] <= '9'
		rightDigit := right[rightIndex] >= '0' && right[rightIndex] <= '9'
		if leftDigit && rightDigit {
			leftEnd := leftIndex
			for leftEnd < len(left) && left[leftEnd] >= '0' && left[leftEnd] <= '9' {
				leftEnd++
			}
			rightEnd := rightIndex
			for rightEnd < len(right) && right[rightEnd] >= '0' && right[rightEnd] <= '9' {
				rightEnd++
			}
			leftNumber := strings.TrimLeft(left[leftIndex:leftEnd], "0")
			rightNumber := strings.TrimLeft(right[rightIndex:rightEnd], "0")
			if len(leftNumber) < len(rightNumber) {
				return -1
			}
			if len(leftNumber) > len(rightNumber) {
				return 1
			}
			if comparison := strings.Compare(leftNumber, rightNumber); comparison != 0 {
				return comparison
			}
			leftIndex, rightIndex = leftEnd, rightEnd
			continue
		}

		leftRune, leftSize := utf8.DecodeRuneInString(left[leftIndex:])
		rightRune, rightSize := utf8.DecodeRuneInString(right[rightIndex:])
		if leftRune < rightRune {
			return -1
		}
		if leftRune > rightRune {
			return 1
		}
		leftIndex += leftSize
		rightIndex += rightSize
	}
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	return 0
}
