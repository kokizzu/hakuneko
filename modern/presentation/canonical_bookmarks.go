package presentation

import (
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func groupCanonicalBookmarks(items []model.Bookmark, sources []model.CanonicalTitleSource, cachedByTitle map[string][]model.CachedChapter, downloadedByTitle map[string]map[string]struct{}, downloadedReady bool) []model.Bookmark {
	sourceByKey := make(map[string]model.CanonicalTitleSource, len(sources))
	for _, source := range sources {
		sourceByKey[downloadUsageKey(source.Connector, source.MangaID)] = source
	}
	type titleGroup struct {
		id      string
		members []model.Bookmark
	}
	groups := make(map[string]*titleGroup)
	order := make([]string, 0, len(items))
	for _, item := range items {
		mapping, ok := sourceByKey[downloadUsageKey(item.Connector, item.MangaID)]
		if !ok {
			// A missing mapping should not make a legacy bookmark disappear from
			// the library; keep it as an independent row until the next migration.
			mapping.TitleID = item.Connector + "\x00" + item.MangaID
			mapping.Title = item.Title
			mapping.SourceTitle = item.Title
			mapping.Connector = item.Connector
			mapping.MangaID = item.MangaID
			mapping.ConnectorName = item.ConnectorName
			mapping.IsPrimary = true
		}
		group := groups[mapping.TitleID]
		if group == nil {
			group = &titleGroup{id: mapping.TitleID}
			groups[mapping.TitleID] = group
			order = append(order, mapping.TitleID)
		}
		item.CanonicalTitleID = mapping.TitleID
		item.DirectoryName = mapping.DirectoryName
		item.Sources = []model.CanonicalTitleSource{mapping}
		group.members = append(group.members, item)
	}

	result := make([]model.Bookmark, 0, len(groups))
	for _, id := range order {
		group := groups[id]
		if len(group.members) == 0 {
			continue
		}
		uniqueMembers := uniqueCanonicalSourceSnapshots(group.members, cachedByTitle, downloadedByTitle)
		primaryIndex := 0
		for index, member := range uniqueMembers {
			if len(member.Sources) > 0 && member.Sources[0].IsPrimary {
				primaryIndex = index
				break
			}
		}
		primary := uniqueMembers[primaryIndex]
		combined := primary
		combined.Sources = nil
		combined.Tags = nil
		combined.DownloadedBytes = 0
		combined.DownloadedPages = 0
		combined.DownloadedChapters = 0
		combined.PendingPageCounts = 0
		combined.KnownChapters = 0
		combined.FullyDownloaded = false
		combined.PageCountsReady = downloadedReady
		combined.LastDownloadedAt = nil
		combined.LastReadAt = nil
		combined.LastReadChapter = ""
		combined.LastReadChapterID = ""
		combined.LastReadTitleKey = ""
		combined.LastReadConnector = ""
		combined.LastReadMangaID = ""
		combined.LastReadStatus = ""
		combined.LastReadPage = 0
		combined.ReadingState = bookmarkReadingNotStarted
		combined.SourceCount = len(uniqueMembers)

		tagSet := make(map[string]string)
		knownChapters := newBookmarkChapterSet()
		downloadedChapters := newBookmarkChapterSet()
		readIndex := -1
		for index, member := range group.members {
			if member.LastDownloadedAt != nil && (combined.LastDownloadedAt == nil || member.LastDownloadedAt.After(*combined.LastDownloadedAt)) {
				value := *member.LastDownloadedAt
				combined.LastDownloadedAt = &value
			}
			hasReadMarker := member.LastReadChapter != "" || member.LastReadChapterID != "" || member.LastReadTitleKey != ""
			newerRead := member.LastReadAt != nil && (combined.LastReadAt == nil || member.LastReadAt.After(*combined.LastReadAt))
			firstUndatedRead := hasReadMarker && readIndex < 0 && combined.LastReadChapter == ""
			if newerRead || firstUndatedRead {
				if member.LastReadAt != nil {
					value := *member.LastReadAt
					combined.LastReadAt = &value
				}
				readIndex = index
				combined.LastReadChapter = member.LastReadChapter
				combined.LastReadChapterID = member.LastReadChapterID
				combined.LastReadTitleKey = member.LastReadTitleKey
				combined.LastReadConnector = member.Connector
				combined.LastReadMangaID = member.MangaID
				combined.LastReadStatus = member.LastReadStatus
				combined.LastReadPage = member.LastReadPage
			}
			if member.ImportedAt.Before(combined.ImportedAt) {
				combined.ImportedAt = member.ImportedAt
			}
			if member.Rating == nil && combined.Rating == nil && member.RatingMatchedTitle != "" {
				combined.Rating = member.Rating
				combined.RatingCount = member.RatingCount
				combined.RatingMatchedTitle = member.RatingMatchedTitle
				combined.RatingMALID = member.RatingMALID
				combined.RatingSourceURL = member.RatingSourceURL
				combined.RatingMatchStatus = member.RatingMatchStatus
				combined.RatingUpdatedAt = member.RatingUpdatedAt
			}
			if member.Rating != nil && (combined.Rating == nil || (index == primaryIndex)) {
				combined.Rating = member.Rating
				combined.RatingCount = member.RatingCount
				combined.RatingMatchedTitle = member.RatingMatchedTitle
				combined.RatingMALID = member.RatingMALID
				combined.RatingSourceURL = member.RatingSourceURL
				combined.RatingMatchStatus = member.RatingMatchStatus
				combined.RatingUpdatedAt = member.RatingUpdatedAt
			}
			for _, tag := range member.Tags {
				key := strings.ToLower(strings.TrimSpace(tag))
				if key != "" {
					if _, exists := tagSet[key]; !exists {
						tagSet[key] = strings.TrimSpace(tag)
					}
				}
			}
			usageKey := downloadUsageKey(member.Connector, member.MangaID)
			for _, chapter := range cachedByTitle[usageKey] {
				knownChapters.add(chapter.Title, chapter.Language)
			}
			for chapterKey := range downloadedByTitle[usageKey] {
				title, language := bookmarkChapterKeyParts(chapterKey)
				if strings.EqualFold(member.Connector, "nhentai") {
					title, language = "Oneshot", "en"
				}
				downloadedChapters.add(title, language)
			}
			if strings.EqualFold(member.Connector, "nhentai") {
				knownChapters.add("Oneshot", "en")
				if len(downloadedByTitle[usageKey]) > 0 {
					downloadedChapters.add("Oneshot", "en")
				}
			}
		}
		for _, member := range uniqueMembers {
			mapping := member.Sources[0]
			mapping.DownloadedBytes = member.DownloadedBytes
			mapping.DownloadedChapters = member.DownloadedChapters
			mapping.DownloadedPages = member.DownloadedPages
			combined.Sources = append(combined.Sources, mapping)
			combined.DownloadedBytes += member.DownloadedBytes
			combined.DownloadedPages += member.DownloadedPages
			combined.PendingPageCounts += member.PendingPageCounts
			combined.PageCountsReady = combined.PageCountsReady && member.PageCountsReady
		}
		sort.SliceStable(combined.Sources, func(i, j int) bool {
			if combined.Sources[i].IsPrimary != combined.Sources[j].IsPrimary {
				return combined.Sources[i].IsPrimary
			}
			return strings.ToLower(combined.Sources[i].ConnectorName+combined.Sources[i].Connector) < strings.ToLower(combined.Sources[j].ConnectorName+combined.Sources[j].Connector)
		})
		for _, tag := range tagSet {
			combined.Tags = append(combined.Tags, tag)
		}
		sort.Slice(combined.Tags, func(i, j int) bool { return strings.ToLower(combined.Tags[i]) < strings.ToLower(combined.Tags[j]) })
		combined.KnownChapters = knownChapters.count()
		combined.DownloadedChapters = downloadedChapters.count()
		if combined.Connector == "nhentai" {
			combined.KnownChapters = 1
			if downloadedChapters.count() > 0 {
				combined.DownloadedChapters = 1
			}
		}
		matched := 0
		for _, chapter := range knownChapters.items {
			if downloadedChapters.contains(chapter.title, chapter.language) {
				matched++
			}
		}
		if combined.Connector == "nhentai" && combined.DownloadedChapters > 0 {
			matched = 1
		}
		combined.FullyDownloaded = isFullyDownloaded(combined.KnownChapters, matched, downloadedReady)
		if readIndex >= 0 {
			read := group.members[readIndex]
			combined.ReadingState = combinedReadingState(combined, read, cachedByTitle, group.members)
		}
		result = append(result, combined)
	}
	return result
}

func uniqueCanonicalSourceSnapshots(members []model.Bookmark, cachedByTitle map[string][]model.CachedChapter, downloadedByTitle map[string]map[string]struct{}) []model.Bookmark {
	result := make([]model.Bookmark, 0, len(members))
	for _, member := range members {
		if !strings.EqualFold(strings.TrimSpace(member.Connector), "mangadex") {
			result = append(result, member)
			continue
		}
		canonicalID := domain.CanonicalMangaDexMangaID(member.MangaID)
		if canonicalID == "" {
			result = append(result, member)
			continue
		}

		duplicateIndex := -1
		for index, existing := range result {
			if !strings.EqualFold(strings.TrimSpace(existing.Connector), "mangadex") || domain.CanonicalMangaDexMangaID(existing.MangaID) != canonicalID {
				continue
			}
			if sameCanonicalSourceSnapshot(existing, member, cachedByTitle, downloadedByTitle) {
				duplicateIndex = index
				break
			}
		}
		if duplicateIndex < 0 {
			result = append(result, member)
			continue
		}

		// Keep the canonical primary row as the displayed source when the
		// duplicate alias was imported first. All original rows are still
		// processed later for tags, timestamps, and reading progress.
		if len(member.Sources) > 0 && member.Sources[0].IsPrimary && (len(result[duplicateIndex].Sources) == 0 || !result[duplicateIndex].Sources[0].IsPrimary) {
			result[duplicateIndex] = member
		}
	}
	return result
}

func sameCanonicalSourceSnapshot(left, right model.Bookmark, cachedByTitle map[string][]model.CachedChapter, downloadedByTitle map[string]map[string]struct{}) bool {
	if left.DownloadedBytes != right.DownloadedBytes || left.DownloadedChapters != right.DownloadedChapters || left.DownloadedPages != right.DownloadedPages || left.PendingPageCounts != right.PendingPageCounts || left.PageCountsReady != right.PageCountsReady {
		return false
	}
	if len(left.Sources) != 1 || len(right.Sources) != 1 {
		return false
	}
	leftSource, rightSource := left.Sources[0], right.Sources[0]
	if leftSource.ChapterCount != rightSource.ChapterCount || leftSource.LatestChapterTitle != rightSource.LatestChapterTitle {
		return false
	}
	if !sameCachedChapterSnapshot(cachedByTitle[downloadUsageKey(left.Connector, left.MangaID)], cachedByTitle[downloadUsageKey(right.Connector, right.MangaID)]) {
		return false
	}
	if !sameChapterKeySet(downloadedByTitle[downloadUsageKey(left.Connector, left.MangaID)], downloadedByTitle[downloadUsageKey(right.Connector, right.MangaID)]) {
		return false
	}
	return true
}

func sameCachedChapterSnapshot(left, right []model.CachedChapter) bool {
	if len(left) != len(right) {
		return false
	}
	leftKeys := make([]string, 0, len(left))
	rightKeys := make([]string, 0, len(right))
	for _, chapter := range left {
		leftKeys = append(leftKeys, chapter.ID+"\x00"+chapter.Title+"\x00"+chapter.Language)
	}
	for _, chapter := range right {
		rightKeys = append(rightKeys, chapter.ID+"\x00"+chapter.Title+"\x00"+chapter.Language)
	}
	sort.Strings(leftKeys)
	sort.Strings(rightKeys)
	for index := range leftKeys {
		if leftKeys[index] != rightKeys[index] {
			return false
		}
	}
	return true
}

func sameChapterKeySet(left, right map[string]struct{}) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if _, exists := right[key]; !exists {
			return false
		}
	}
	return true
}

func canonicalBookmarkSourceKey(connector, mangaID string) string {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "mangadex" {
		if canonicalID := domain.CanonicalMangaDexMangaID(mangaID); canonicalID != "" {
			mangaID = canonicalID
		}
	}
	return downloadUsageKey(connector, mangaID)
}

type bookmarkChapter struct {
	title    string
	language string
	number   string
}

type bookmarkChapterSet struct {
	items    []bookmarkChapter
	byExact  map[string]int
	byNumber map[string][]int
}

func newBookmarkChapterSet() *bookmarkChapterSet {
	return &bookmarkChapterSet{byExact: make(map[string]int), byNumber: make(map[string][]int)}
}

func (set *bookmarkChapterSet) add(title, language string) {
	title = strings.TrimSpace(title)
	language = strings.ToLower(strings.TrimSpace(language))
	key := canonicalChapterIdentity(title, language)
	if key == "" {
		return
	}
	if _, found := set.byExact[key]; found {
		return
	}
	number := domain.CanonicalChapterNumber(title)
	if existing := set.matching(title, language, number); existing >= 0 {
		return
	}
	index := len(set.items)
	set.items = append(set.items, bookmarkChapter{title: title, language: language, number: number})
	set.byExact[key] = index
	if number != "" {
		set.byNumber[number] = append(set.byNumber[number], index)
	}
}

func (set *bookmarkChapterSet) contains(title, language string) bool {
	title = strings.TrimSpace(title)
	language = strings.ToLower(strings.TrimSpace(language))
	key := canonicalChapterIdentity(title, language)
	if _, found := set.byExact[key]; found && key != "" {
		return true
	}
	return set.matching(title, language, domain.CanonicalChapterNumber(title)) >= 0
}

func (set *bookmarkChapterSet) matching(title, language, number string) int {
	if number == "" {
		return -1
	}
	match := -1
	for _, index := range set.byNumber[number] {
		candidate := set.items[index]
		if candidate.language != language || !domain.SameCanonicalChapterTitle(candidate.title, title) {
			continue
		}
		if match >= 0 {
			// A volume-less chapter that could refer to multiple distinct
			// volumes is deliberately left unmatched.
			return -1
		}
		match = index
	}
	return match
}

func (set *bookmarkChapterSet) count() int {
	return len(set.items)
}

func bookmarkChapterKeyParts(key string) (title, language string) {
	key = strings.ToLower(strings.TrimSpace(key))
	if title, language, found := strings.Cut(key, " lang "); found && language != "" {
		return strings.TrimSpace(title), strings.TrimSpace(language)
	}
	return key, ""
}

func canonicalChapterIdentity(title, language string) string {
	key := domain.ChapterTitleKey(title, language)
	if key == "" {
		return ""
	}
	return strings.ToLower(key)
}

func combinedReadingState(group, lastRead model.Bookmark, cachedByTitle map[string][]model.CachedChapter, members []model.Bookmark) string {
	if lastRead.LastReadChapter == "" && lastRead.LastReadChapterID == "" && lastRead.LastReadTitleKey == "" {
		return bookmarkReadingNotStarted
	}
	if lastRead.LastReadStatus != model.ReadingStatusRead {
		return bookmarkReadingStarted
	}
	if strings.EqualFold(lastRead.Connector, "nhentai") {
		return bookmarkReadingFinished
	}
	language := ""
	if _, value, found := strings.Cut(lastRead.LastReadTitleKey, " lang "); found {
		language = value
	}
	latest := lastRead.LastReadChapter
	for _, member := range members {
		for _, chapter := range cachedByTitle[downloadUsageKey(member.Connector, member.MangaID)] {
			if language != "" && !strings.EqualFold(chapter.Language, language) {
				continue
			}
			if compareNaturalChapterTitles(chapter.Title, latest) > 0 {
				latest = chapter.Title
			}
		}
	}
	if compareNaturalChapterTitles(lastRead.LastReadChapter, latest) < 0 {
		return bookmarkReadingStarted
	}
	return bookmarkReadingFinished
}
