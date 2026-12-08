package presentation

import (
	"strings"
	"unicode"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const (
	bookmarkReadingNotStarted = "not-started"
	bookmarkReadingStarted    = "started"
	bookmarkReadingFinished   = "finished"
)

func bookmarkReadingState(bookmark model.Bookmark, chapters []model.CachedChapter) string {
	if bookmark.LastReadChapter == "" && bookmark.LastReadChapterID == "" && bookmark.LastReadTitleKey == "" {
		return bookmarkReadingNotStarted
	}
	if bookmark.LastReadStatus != model.ReadingStatusRead {
		return bookmarkReadingStarted
	}
	if bookmark.Connector == "nhentai" {
		return bookmarkReadingFinished
	}

	lastReadIndex := -1
	for index, chapter := range chapters {
		if bookmark.LastReadChapterID != "" && chapter.ID == bookmark.LastReadChapterID {
			lastReadIndex = index
			break
		}
		if bookmark.LastReadTitleKey != "" && domain.ChapterTitleKey(chapter.Title, chapter.Language) == bookmark.LastReadTitleKey {
			lastReadIndex = index
			break
		}
	}
	lastRead := model.CachedChapter{ID: bookmark.LastReadChapterID, Title: bookmark.LastReadChapter}
	if lastReadIndex >= 0 {
		lastRead = chapters[lastReadIndex]
	}
	if lastRead.Language == "" {
		if _, language, found := strings.Cut(bookmark.LastReadTitleKey, " lang "); found {
			lastRead.Language = language
		}
	}
	if len(chapters) == 0 {
		// With no known chapter list, there is no evidence of a newer chapter.
		return bookmarkReadingFinished
	}

	var latest model.CachedChapter
	if lastReadIndex >= 0 {
		latest = lastRead
	} else {
		for _, chapter := range chapters {
			if lastRead.Language == "" || chapter.Language == lastRead.Language {
				latest = chapter
				break
			}
		}
		if latest.ID == "" {
			return bookmarkReadingFinished
		}
	}
	for _, chapter := range chapters {
		if lastRead.Language != "" && chapter.Language != lastRead.Language {
			continue
		}
		comparison := compareNaturalChapterTitles(chapter.Title, latest.Title)
		if comparison > 0 || (comparison == 0 && compareNaturalChapterTitles(chapter.ID, latest.ID) > 0) {
			latest = chapter
		}
	}
	if compareNaturalChapterTitles(lastRead.Title, latest.Title) >= 0 {
		return bookmarkReadingFinished
	}
	return bookmarkReadingStarted
}

// compareNaturalChapterTitles compares digit runs numerically, so Chapter 10
// sorts after Chapter 9 when deciding whether the current read is still latest.
func compareNaturalChapterTitles(left, right string) int {
	leftRunes := []rune(strings.ToLower(strings.TrimSpace(left)))
	rightRunes := []rune(strings.ToLower(strings.TrimSpace(right)))
	for leftIndex, rightIndex := 0, 0; leftIndex < len(leftRunes) && rightIndex < len(rightRunes); {
		leftDigit, rightDigit := unicode.IsDigit(leftRunes[leftIndex]), unicode.IsDigit(rightRunes[rightIndex])
		if leftDigit && rightDigit {
			leftStart, rightStart := leftIndex, rightIndex
			for leftIndex < len(leftRunes) && unicode.IsDigit(leftRunes[leftIndex]) {
				leftIndex++
			}
			for rightIndex < len(rightRunes) && unicode.IsDigit(rightRunes[rightIndex]) {
				rightIndex++
			}
			leftNumber := strings.TrimLeft(string(leftRunes[leftStart:leftIndex]), "0")
			rightNumber := strings.TrimLeft(string(rightRunes[rightStart:rightIndex]), "0")
			if leftNumber == "" {
				leftNumber = "0"
			}
			if rightNumber == "" {
				rightNumber = "0"
			}
			if len(leftNumber) < len(rightNumber) {
				return -1
			}
			if len(leftNumber) > len(rightNumber) {
				return 1
			}
			if comparison := strings.Compare(leftNumber, rightNumber); comparison != 0 {
				return comparison
			}
			continue
		}
		if leftRunes[leftIndex] < rightRunes[rightIndex] {
			return -1
		}
		if leftRunes[leftIndex] > rightRunes[rightIndex] {
			return 1
		}
		leftIndex++
		rightIndex++
	}
	if len(leftRunes) < len(rightRunes) {
		return -1
	}
	if len(leftRunes) > len(rightRunes) {
		return 1
	}
	return 0
}
