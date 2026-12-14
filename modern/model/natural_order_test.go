package model

import "testing"

func TestCompareChapterTitlesUsesNaturalNumbers(t *testing.T) {
	ordered := []string{"Chapter 1", "Chapter 2", "Chapter 10", "Chapter 11"}
	for index := 1; index < len(ordered); index++ {
		if got := CompareChapterTitles(ordered[index-1], ordered[index]); got >= 0 {
			t.Fatalf("CompareChapterTitles(%q, %q) = %d; want earlier chapter first", ordered[index-1], ordered[index], got)
		}
	}
}
