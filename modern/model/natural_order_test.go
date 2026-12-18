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

func TestCompareChapterTitlesOrdersEpisodeAndChapterNumbers(t *testing.T) {
	if got := CompareChapterTitles("Episode 19", "Ch.189.5"); got >= 0 {
		t.Fatalf("CompareChapterTitles(%q, %q) = %d; want Episode 19 before Chapter 189.5", "Episode 19", "Ch.189.5", got)
	}
	if got := CompareChapterTitles("Episode 120", "Episode 19"); got <= 0 {
		t.Fatalf("CompareChapterTitles(%q, %q) = %d; want Episode 120 after Episode 19", "Episode 120", "Episode 19", got)
	}
}
