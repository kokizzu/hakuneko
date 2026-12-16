package domain

import "testing"

func TestSameCanonicalChapterTitleRequiresCompatibleVariants(t *testing.T) {
	tests := []struct {
		name, left, right string
		want              bool
	}{
		{name: "volume chapter versus plain chapter", left: "Vol.01 Ch.0001 (en) [7553500a-a00b-4464-9e4c-3f69fa18340b]", right: "Chapter 1", want: true},
		{name: "latest chapter across formats", left: "Vol.06 Ch.0041 (en) [3cc5b54a-b20e-4fc5-b2aa-bb51fed328dc]", right: "Chapter 41", want: true},
		{name: "bare numeric chapter versus chapter prefix", left: "1", right: "Chapter 1", want: true},
		{name: "bare decimal chapter versus chapter prefix", left: "23.5", right: "Chapter 23.5", want: true},
		{name: "different explicit volumes", left: "Vol.01 Ch.0001", right: "Vol.02 Ch.0001", want: false},
		{name: "different chapter parts", left: "Vol.01 Ch.0001 Part 1", right: "Chapter 1 Part 2", want: false},
		{name: "part versus whole chapter", left: "Chapter 1 Part 1", right: "Chapter 1", want: false},
		{name: "special versus regular chapter", left: "Chapter 1 Special", right: "Chapter 1", want: false},
		{name: "different special installments", left: "Chapter 1 Extra 1", right: "Chapter 1 Extra 2", want: false},
		{name: "decimal chapter remains distinct", left: "Chapter 1.1", right: "Chapter 1", want: false},
		{name: "subtitle differences", left: "Vol.01 Ch.0001 - First Day", right: "Chapter 1 - A New Beginning", want: true},
		{name: "exact unnumbered title", left: "Oneshot lang en", right: "Oneshot lang en", want: true},
		{name: "unparseable titles are not guessed", left: "Side story", right: "Bonus", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := SameCanonicalChapterTitle(test.left, test.right); got != test.want {
				t.Fatalf("SameCanonicalChapterTitle(%q, %q) = %v, want %v", test.left, test.right, got, test.want)
			}
		})
	}
}
