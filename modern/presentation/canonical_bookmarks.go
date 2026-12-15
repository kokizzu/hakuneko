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
		primaryIndex := 0
		for index, member := range group.members {
			if len(member.Sources) > 0 && member.Sources[0].IsPrimary {
				primaryIndex = index
				break
			}
		}
		primary := group.members[primaryIndex]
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
		combined.SourceCount = len(group.members)

		tagSet := make(map[string]string)
		knownChapters := make(map[string]model.CachedChapter)
		downloadedChapters := make(map[string]struct{})
		readIndex := -1
		for index, member := range group.members {
			mapping := member.Sources[0]
			combined.Sources = append(combined.Sources, mapping)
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
			combined.DownloadedBytes += member.DownloadedBytes
			combined.DownloadedPages += member.DownloadedPages
			combined.PendingPageCounts += member.PendingPageCounts
			combined.PageCountsReady = combined.PageCountsReady && member.PageCountsReady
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
				key := canonicalChapterIdentity(chapter.Title, chapter.Language)
				if key != "" {
					knownChapters[key] = chapter
				}
			}
			for chapterKey := range downloadedByTitle[usageKey] {
				key := canonicalChapterIdentity(chapterKey, "")
				if strings.EqualFold(member.Connector, "nhentai") {
					key = "oneshot"
				}
				downloadedChapters[key] = struct{}{}
			}
			if strings.EqualFold(member.Connector, "nhentai") {
				knownChapters["oneshot"] = model.CachedChapter{Title: "Oneshot", Language: "en"}
				if len(downloadedByTitle[usageKey]) > 0 {
					downloadedChapters["oneshot"] = struct{}{}
				}
			}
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
		combined.KnownChapters = len(knownChapters)
		combined.DownloadedChapters = len(downloadedChapters)
		if combined.Connector == "nhentai" {
			combined.KnownChapters = 1
			if len(downloadedChapters) > 0 {
				combined.DownloadedChapters = 1
			}
		}
		matched := 0
		for chapter := range downloadedChapters {
			if _, ok := knownChapters[chapter]; ok {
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
