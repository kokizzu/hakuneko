package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

type sourceRecord struct {
	connector, connectorName, mangaID string
	title, canonicalTitle, titleID    string
	directoryName                     string
}

type sourceKey struct {
	connector, mangaID string
}

type sourceIndex struct {
	byConnector map[string]map[string]map[sourceKey]sourceRecord
}

type legacyConnectorFolderAlias struct {
	folder string
	title  string
}

type legacyTitleFolderAlias struct {
	mangaID string
	folder  string
}

type archiveRecord struct {
	path, topLevel, titleFolder, extension string
	status, reason                         string
	connector, mangaID, titleID            string
	title, directoryName                   string
	sizeBytes                              int64
	modifiedNS                             int64
}

var legacyConnectorFolderAliases = map[string][]string{
	"isekaiscan": {"IsekaiScan.to"},
	"kisscomic":  {"ReadComicOnline.li (KissComic)"},
}

var legacyScopedConnectorFolderAliases = map[string][]legacyConnectorFolderAlias{
	"comick": {{folder: "MangaDex", title: "Arctic Cold War"}},
	"mangak": {{folder: "ReadWebtoons", title: "Miss Mystic"}},
	"mangakatana": {
		{folder: "MangaHasu", title: "An Evil Dragon That Was Sealed Away For 300 Years Became My Friend"},
		{folder: "MangaDex", title: "Akame ga Kiru! 1.5"},
		{folder: "MangaDex", title: "BJ Archmage"},
		{folder: "MangaDex", title: "Bonnou☆Saiyuuki"},
	},
	"mangaread": {
		{folder: "MangaHasu", title: "A Warrior Exiled by the Hero and His Lover"},
		{folder: "Manhua Us", title: "The Max-Level Player’s 100th Regression"},
		{folder: "MangaHere", title: "Chronicles of Heavenly Demon"},
		{folder: "MangaKakalotFun", title: "Chronicles of Heavenly Demon"},
	},
	"mangatown": {
		{folder: "MangaDex", title: "\"Koko wa Makasete Sakini Ike!\" wo shitai Shinitagari no Nozomanu Uchuu Gekokujou"},
		{folder: "MangaHere", title: "Ansatsu Skill de Isekai Saikyou"},
	},
	"mangahere": {
		{folder: "MangaDex", title: "Houkago Bitch Craft"},
		{folder: "MangaFreak", title: "KissxSis"},
		{folder: "MangaKakalotFun", title: "Honkai Impact 3rd Moon Shadow"},
		{folder: "MangaKakalotFun", title: "Honkai Impact 3rd Anti Entropy Invasion"},
		{folder: "MangaNelo", title: "Medical Return"},
		{folder: "MangaTown", title: "Mushoku Tensei Isekai Ittara Honki Dasu"},
		{folder: "MangaNT", title: "Shinmai Ossan Bouken sha Saikyou paati ni shinu hodo kitae rarete Muteki ni naru"},
	},
	"mangadot": {
		{folder: "MangaDex", title: "A Saintess That Can't Be Exiled"},
		{folder: "MangaDex", title: "Conception Colosseum!"},
	},
	"kissmangain": {{folder: "MangaHere", title: "A Returner's Magic Should Be Special"}},
	"xcomic":      {{folder: "MangaDex", title: "A Day With Rinko-chan"}},
	"mangadex": {
		{folder: "MangaNelo", title: "Shini Yasui Koushaku Reijou to Shichi-nin no Kikoushi"},
		{folder: "Manganato", title: "Shini Yasui Koushaku Reijou to Shichi-nin no Kikoushi"},
		{folder: "MangaNelo", title: "Saikyou no Madoshi. Hisa ni Ya wo Ukete Shimatta no de Inaka no Eihei ni Naru"},
	},
}

var legacyScopedTitleFolderAliases = map[string][]legacyTitleFolderAlias{
	"batoto": {
		{mangaID: "/series/109915/tada-de-wa-dakaremasen", folder: "Tada de wa Dakaremasen"},
		{mangaID: "/series/26511/the-ruler-of-the-land", folder: "The Ruler of the Land"},
	},
	"komiku": {
		{mangaID: "/manga/god-game/", folder: "God Game"},
		{mangaID: "/manga/gakuen-1-no-bishoujo-wa-x-x-eshi-no-ore-ni-horeteiru/", folder: "Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!?"},
		{mangaID: "/manga/is-it-tough-being-a-friend/", folder: "Is it Tough Being a Friend?"},
		{mangaID: "/manga/isekai-de-haishin-katsudou-wo-shitara-tairyou-no-yandere-shinja-wo-umidashite-shimatta-ken/", folder: "Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken"},
		{mangaID: "/manga/isekai-ni-kita-boku-wa-kiyoubinbode-subaya-sa-tayorina-tabi-o-suru/", folder: "Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru"},
	},
	"komikindo": {{mangaID: "/manga/gachiakuta/", folder: "Gachiakuta"}},
	"mangant":   {{mangaID: "/manga/boys-abyss-32356", folder: "Boy's Abyss"}},
	"mangadex": {
		{mangaID: "https://mangadex.org/title/feb3e599-d4af-43cc-b7d3-564e7645776b", folder: "Can't Escape From Tatsumigahara's Love"},
		{mangaID: "https://mangadex.org/title/e5b86815-b2f6-4f3e-a5ac-374a9423235f/astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem", folder: "Astro King - Summoned as a Hero, I Turned Out to Be Low Rank, so I Made a Maid Harem!"},
		{mangaID: "https://mangadex.org/title/30b68b83-d8cd-46c2-ad6c-e2eca355ab36/deathbound-dukes-daughter-and-the-seven-nobles", folder: "Deathbound Duke's Daughter And Seven Noblemen"},
		{mangaID: "https://mangadex.org/title/078309e3-40cc-4584-822e-ad4577336d58", folder: "The Strongest Wizard Becomes A Countryside Guardsman After Taking An Arrow To The Knee"},
	},
	"mangahere": {
		{mangaID: "/manga/houkago_bitch_craft/", folder: "After School Bitchcraft"},
		{mangaID: "/manga/dokyuu_hentai_hxeros/", folder: "Dokyuu Hentai Exloss"},
		{mangaID: "/manga/honkai_impact_3rd_anti_entropy_invasion/", folder: "Honkai Impact 3 - Anti-Entropy Invasion"},
		{mangaID: "/manga/honkai_impact_3rd_moon_shadow/", folder: "Honkai Impact 3 - Moon Shadow"},
		{mangaID: "/manga/shinmai_ossan_bouken_sha_saikyou_paati_ni_shinu_hodo_kitae_rarete_muteki_ni_naru/", folder: "Shinmai Ossan Bouken-sha, Saikyou Paati Ni Shinu Hodo Kitae Rarete Muteki Ni Naru. (manga)"},
	},
	"mangakakalotfun": {{mangaID: "astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem", folder: "Astro King - Summoned As A Hero, I Turned Out To Be Low Rank, So I Made A Maid Harem!"}},
	"mangatown":       {{mangaID: "https://mangatown.com/manga/ansatsu_skill_de_isekai_saikyou/", folder: "Ansatsu Skill de Isekai Saikyou - Renkinjutsu to Ansatsujutsu o Kiwameta Ore wa, Sekai o Kage kara Shihai Suru"}},
}

type sample struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Title  string `json:"title,omitempty"`
}

type summary struct {
	Database         string         `json:"database"`
	SourceRoot       string         `json:"sourceRoot"`
	Manifest         string         `json:"manifest"`
	TotalFiles       int            `json:"totalFiles"`
	ArchiveFiles     int            `json:"archiveFiles"`
	Matched          int            `json:"matchedExistingSource"`
	NoCanonicalTitle int            `json:"matchedWithoutCanonicalTitle"`
	Unmatched        map[string]int `json:"unmatchedByReason"`
	Samples          []sample       `json:"samples,omitempty"`
	ElapsedMS        int64          `json:"elapsedMs"`
}

type manifestReport struct {
	Manifest                string               `json:"manifest"`
	Database                string               `json:"database"`
	SourceRoot              string               `json:"sourceRoot"`
	State                   string               `json:"state"`
	TotalFiles              int                  `json:"totalFiles"`
	ArchiveFiles            int                  `json:"archiveFiles"`
	Matched                 int                  `json:"matchedExistingSource"`
	MatchedWithoutCanonical int                  `json:"matchedWithoutCanonicalTitle"`
	Unmatched               map[string]int       `json:"unmatchedByReason"`
	BlockedByFolder         []folderStatusReport `json:"blockedByFolder"`
}

type folderStatusReport struct {
	TopLevel string                  `json:"topLevel"`
	Status   string                  `json:"status"`
	Count    int                     `json:"count"`
	Samples  []archiveManifestSample `json:"samples,omitempty"`
}

type archiveManifestSample struct {
	Path        string `json:"path"`
	TitleFolder string `json:"titleFolder"`
	Extension   string `json:"extension"`
	Reason      string `json:"reason,omitempty"`
	Connector   string `json:"connector,omitempty"`
	Title       string `json:"title,omitempty"`
}

func main() {
	database := flag.String("database", "", "read-only HakuNeko SQLite database")
	root := flag.String("source-root", "", "legacy archive root to inspect")
	manifest := flag.String("manifest", "", "new durable SQLite match-audit path")
	reportManifestPath := flag.String("report-manifest", "", "read-only grouped report from an existing audit manifest")
	flag.Parse()

	started := time.Now()
	if strings.TrimSpace(*reportManifestPath) != "" {
		result, err := reportManifest(context.Background(), *reportManifestPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	result, err := audit(context.Background(), *database, *root, *manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func reportManifest(ctx context.Context, manifestPath string) (manifestReport, error) {
	if strings.TrimSpace(manifestPath) == "" {
		return manifestReport{}, errors.New("report-manifest is required")
	}
	absPath, err := filepath.Abs(manifestPath)
	if err != nil {
		return manifestReport{}, fmt.Errorf("resolve audit manifest path: %w", err)
	}
	db, err := openReadOnlySQLite(absPath)
	if err != nil {
		return manifestReport{}, fmt.Errorf("open audit manifest read-only: %w", err)
	}
	defer db.Close()

	result := manifestReport{Manifest: absPath}
	var unmatchedJSON string
	if err := db.QueryRowContext(ctx, `SELECT database_path,source_root,state,total_files,archive_files,matched,matched_without_canonical,unmatched_json FROM audit_meta WHERE id=1`).Scan(
		&result.Database, &result.SourceRoot, &result.State, &result.TotalFiles, &result.ArchiveFiles, &result.Matched, &result.MatchedWithoutCanonical, &unmatchedJSON); err != nil {
		return manifestReport{}, fmt.Errorf("read audit manifest summary: %w", err)
	}
	if result.State != "complete" {
		return manifestReport{}, fmt.Errorf("audit manifest state is %q, not complete", result.State)
	}
	if err := json.Unmarshal([]byte(unmatchedJSON), &result.Unmatched); err != nil {
		return manifestReport{}, fmt.Errorf("decode audit mismatch counts: %w", err)
	}
	if result.Unmatched == nil {
		result.Unmatched = map[string]int{}
	}

	rows, err := db.QueryContext(ctx, `SELECT source_path,top_level,title_folder,extension,status,reason,connector,title
FROM archives WHERE status <> 'matched' OR directory_name = ''
ORDER BY top_level,status,source_path`)
	if err != nil {
		return manifestReport{}, fmt.Errorf("query blocked archive rows: %w", err)
	}
	defer rows.Close()
	groupIndexes := make(map[string]int)
	for rows.Next() {
		var path, topLevel, titleFolder, extension, status, reason, connector, title string
		if err := rows.Scan(&path, &topLevel, &titleFolder, &extension, &status, &reason, &connector, &title); err != nil {
			return manifestReport{}, fmt.Errorf("read blocked archive row: %w", err)
		}
		key := topLevel + "\x00" + status
		index, found := groupIndexes[key]
		if !found {
			index = len(result.BlockedByFolder)
			groupIndexes[key] = index
			result.BlockedByFolder = append(result.BlockedByFolder, folderStatusReport{TopLevel: topLevel, Status: status})
		}
		group := &result.BlockedByFolder[index]
		group.Count++
		if len(group.Samples) < 3 {
			relativePath, relErr := filepath.Rel(result.SourceRoot, path)
			if relErr != nil || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
				relativePath = path
			}
			group.Samples = append(group.Samples, archiveManifestSample{
				Path: relativePath, TitleFolder: titleFolder, Extension: extension,
				Reason: reason, Connector: connector, Title: title,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return manifestReport{}, fmt.Errorf("finish blocked archive query: %w", err)
	}
	sort.Slice(result.BlockedByFolder, func(i, j int) bool {
		left, right := result.BlockedByFolder[i], result.BlockedByFolder[j]
		if left.Count != right.Count {
			return left.Count > right.Count
		}
		if left.TopLevel != right.TopLevel {
			return left.TopLevel < right.TopLevel
		}
		return left.Status < right.Status
	})
	return result, nil
}

func audit(ctx context.Context, databasePath, sourceRoot, manifestPath string) (summary, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(sourceRoot) == "" || strings.TrimSpace(manifestPath) == "" {
		return summary{}, errors.New("database, source-root, and manifest are required")
	}
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return summary{}, fmt.Errorf("resolve database path: %w", err)
	}
	sourceRoot, err = filepath.Abs(sourceRoot)
	if err != nil {
		return summary{}, fmt.Errorf("resolve source root: %w", err)
	}
	sourceRoot, err = filepath.EvalSymlinks(sourceRoot)
	if err != nil {
		return summary{}, fmt.Errorf("resolve source root symlinks: %w", err)
	}
	rootInfo, err := os.Stat(sourceRoot)
	if err != nil {
		return summary{}, fmt.Errorf("inspect source root: %w", err)
	}
	if !rootInfo.IsDir() {
		return summary{}, fmt.Errorf("source root %q is not a directory", sourceRoot)
	}
	manifestPath, err = filepath.Abs(manifestPath)
	if err != nil {
		return summary{}, fmt.Errorf("resolve manifest path: %w", err)
	}
	if manifestPath == databasePath {
		return summary{}, errors.New("manifest path must not be the live library database")
	}
	if pathWithinRoot(manifestPath, sourceRoot) {
		return summary{}, errors.New("manifest path must be outside the archive source root")
	}
	if _, err := os.Lstat(manifestPath); err == nil {
		return summary{}, fmt.Errorf("refusing to overwrite existing audit manifest %q", manifestPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return summary{}, fmt.Errorf("inspect manifest path: %w", err)
	}

	live, err := openReadOnlySQLite(databasePath)
	if err != nil {
		return summary{}, fmt.Errorf("open live database read-only: %w", err)
	}
	defer live.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tx, err := live.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return summary{}, fmt.Errorf("begin read-only database snapshot: %w", err)
	}
	defer tx.Rollback()
	sources, err := loadSources(ctx, tx)
	if err != nil {
		return summary{}, err
	}
	index := buildSourceIndex(sources)

	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o700); err != nil {
		return summary{}, fmt.Errorf("create manifest directory: %w", err)
	}
	placeholder, err := os.OpenFile(manifestPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return summary{}, fmt.Errorf("create audit manifest: %w", err)
	}
	if err := placeholder.Close(); err != nil {
		return summary{}, err
	}
	keepManifest := false
	defer func() {
		if keepManifest {
			return
		}
		for _, path := range []string{manifestPath, manifestPath + "-journal", manifestPath + "-wal", manifestPath + "-shm"} {
			_ = os.Remove(path)
		}
	}()
	manifest, err := openManifest(manifestPath)
	if err != nil {
		return summary{}, err
	}
	defer manifest.Close()
	if err := createManifestSchema(ctx, manifest); err != nil {
		return summary{}, err
	}
	if _, err := manifest.ExecContext(ctx, `INSERT INTO audit_meta(id,database_path,source_root,state,created_at) VALUES(1,?,?,?,?)`, databasePath, sourceRoot, "scanning", time.Now().UTC().Unix()); err != nil {
		return summary{}, fmt.Errorf("write audit metadata: %w", err)
	}

	result := summary{Database: databasePath, SourceRoot: sourceRoot, Manifest: manifestPath, Unmatched: map[string]int{}}
	txManifest, err := manifest.BeginTx(ctx, nil)
	if err != nil {
		return summary{}, err
	}
	insert, err := txManifest.PrepareContext(ctx, `INSERT INTO archives(source_path,top_level,title_folder,extension,size_bytes,modified_ns,status,reason,connector,manga_id,title_id,title,directory_name) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = txManifest.Rollback()
		return summary{}, err
	}
	result.Samples = make([]sample, 0, 12)
	walkErr := filepath.WalkDir(sourceRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == sourceRoot {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() && filepath.Dir(path) == sourceRoot && strings.EqualFold(entry.Name(), "_ads") {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		result.TotalFiles++
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if !isArchiveExtension(ext) {
			return nil
		}
		result.ArchiveFiles++
		rel, err := filepath.Rel(sourceRoot, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		record := archiveRecord{path: path, extension: ext, sizeBytes: info.Size(), modifiedNS: info.ModTime().UnixNano()}
		if len(parts) > 0 {
			record.topLevel = parts[0]
		}
		if len(parts) > 1 {
			record.titleFolder = parts[1]
		}
		record.status, record.reason, record.connector, record.mangaID, record.titleID, record.title, record.directoryName = resolveArchiveIdentity(record.topLevel, record.titleFolder, index)
		if record.status == "matched" {
			result.Matched++
			if record.directoryName == "" {
				result.NoCanonicalTitle++
			}
		} else {
			result.Unmatched[record.status]++
		}
		if len(result.Samples) < 12 && (record.status != "matched" || record.directoryName == "") {
			result.Samples = append(result.Samples, sample{Path: rel, Status: record.status, Reason: record.reason, Title: record.title})
		}
		if _, err := insert.ExecContext(ctx, rel, record.topLevel, record.titleFolder, record.extension, record.sizeBytes, record.modifiedNS, record.status, record.reason, record.connector, record.mangaID, record.titleID, record.title, record.directoryName); err != nil {
			return fmt.Errorf("record archive %q: %w", rel, err)
		}
		return nil
	})
	if walkErr != nil {
		_ = insert.Close()
		_ = txManifest.Rollback()
		return summary{}, fmt.Errorf("scan legacy archive root: %w", walkErr)
	}
	if err := insert.Close(); err != nil {
		_ = txManifest.Rollback()
		return summary{}, err
	}
	if err := txManifest.Commit(); err != nil {
		return summary{}, err
	}
	if _, err := manifest.ExecContext(ctx, `UPDATE audit_meta SET state='complete',total_files=?,archive_files=?,matched=?,matched_without_canonical=?,unmatched_json=? WHERE id=1`, result.TotalFiles, result.ArchiveFiles, result.Matched, result.NoCanonicalTitle, mustJSON(result.Unmatched)); err != nil {
		return summary{}, fmt.Errorf("finish audit metadata: %w", err)
	}
	keepManifest = true
	return result, nil
}

func loadSources(ctx context.Context, db *sql.Tx) ([]sourceRecord, error) {
	rows, err := db.QueryContext(ctx, `SELECT b.connector,b.connector_name,b.manga_id,b.title,COALESCE(ts.title_id,''),COALESCE(t.title,''),COALESCE(t.directory_name,'')
FROM bookmarks b
LEFT JOIN canonical_title_sources ts ON ts.connector=b.connector AND ts.manga_id=b.manga_id
LEFT JOIN canonical_titles t ON t.title_id=ts.title_id
ORDER BY b.connector,b.title,b.manga_id`)
	if err != nil {
		return nil, fmt.Errorf("read bookmark sources: %w", err)
	}
	defer rows.Close()
	var result []sourceRecord
	for rows.Next() {
		var item sourceRecord
		if err := rows.Scan(&item.connector, &item.connectorName, &item.mangaID, &item.title, &item.titleID, &item.canonicalTitle, &item.directoryName); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func buildSourceIndex(sources []sourceRecord) sourceIndex {
	index := sourceIndex{byConnector: map[string]map[string]map[sourceKey]sourceRecord{}}
	for _, source := range sources {
		key := sourceKey{connector: source.connector, mangaID: source.mangaID}
		aliases := append([]string{source.connector, source.connectorName}, legacyConnectorFolderAliases[strings.ToLower(source.connector)]...)
		titles := []string{source.title, source.canonicalTitle}
		for _, alias := range legacyScopedConnectorFolderAliases[strings.ToLower(source.connector)] {
			aliasTitleKey := folderKey(alias.title)
			if aliasTitleKey != "" && (aliasTitleKey == folderKey(source.title) || aliasTitleKey == folderKey(source.canonicalTitle)) {
				aliases = append(aliases, alias.folder)
			}
		}
		for _, alias := range legacyScopedTitleFolderAliases[strings.ToLower(source.connector)] {
			if alias.mangaID == source.mangaID {
				titles = append(titles, alias.folder)
			}
		}
		for _, alias := range aliases {
			connectorKey := folderKey(alias)
			if connectorKey == "" {
				continue
			}
			if index.byConnector[connectorKey] == nil {
				index.byConnector[connectorKey] = map[string]map[sourceKey]sourceRecord{}
			}
			for _, title := range titles {
				titleKey := folderKey(title)
				if titleKey == "" {
					continue
				}
				if index.byConnector[connectorKey][titleKey] == nil {
					index.byConnector[connectorKey][titleKey] = map[sourceKey]sourceRecord{}
				}
				index.byConnector[connectorKey][titleKey][key] = source
			}
		}
	}
	return index
}

func resolveArchiveIdentity(connectorFolder, titleFolder string, index sourceIndex) (status, reason, connector, mangaID, titleID, title, directoryName string) {
	if strings.HasPrefix(connectorFolder, "_") || strings.EqualFold(connectorFolder, "MixSource") {
		return "mixed-source", "source folder does not identify one connector", "", "", "", "", ""
	}
	byTitle := index.byConnector[folderKey(connectorFolder)]
	if len(byTitle) == 0 {
		return "unknown-connector", "top-level folder does not match a registered connector name", "", "", "", "", ""
	}
	if titleFolder == "" {
		return "missing-title-folder", "archive is not inside a connector/title directory", "", "", "", "", ""
	}
	targetKey := folderKey(titleFolder)
	matched := byTitle[targetKey]
	if len(matched) == 0 {
		return "unknown-title", "title folder does not exactly match a bookmarked source title", "", "", "", "", ""
	}
	if len(matched) != 1 {
		return "ambiguous-title", "title folder matches multiple bookmark source IDs", "", "", "", "", ""
	}
	for _, source := range matched {
		status := "matched"
		reason := "exact normalized connector and title folder match"
		if source.titleID == "" || source.directoryName == "" {
			reason = "source identity matched, but canonical title mapping is missing"
		}
		return status, reason, source.connector, source.mangaID, source.titleID, source.title, source.directoryName
	}
	return "unknown-title", "title folder does not exactly match a bookmarked source title", "", "", "", "", ""
}

func folderKey(value string) string {
	value = model.NormalizeLibraryTitle(value)
	var key strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			key.WriteRune(r)
		}
	}
	return key.String()
}

func pathWithinRoot(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func isArchiveExtension(extension string) bool {
	switch strings.ToLower(extension) {
	case ".cbz", ".zip", ".cbr", ".rar", ".7z":
		return true
	default:
		return false
	}
}

func openReadOnlySQLite(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String() + "?mode=ro"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func openManifest(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func createManifestSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
CREATE TABLE audit_meta (
  id INTEGER PRIMARY KEY CHECK(id=1),
  database_path TEXT NOT NULL,
  source_root TEXT NOT NULL,
  state TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  total_files INTEGER NOT NULL DEFAULT 0,
  archive_files INTEGER NOT NULL DEFAULT 0,
  matched INTEGER NOT NULL DEFAULT 0,
  matched_without_canonical INTEGER NOT NULL DEFAULT 0,
  unmatched_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE archives (
  source_path TEXT PRIMARY KEY,
  top_level TEXT NOT NULL,
  title_folder TEXT NOT NULL,
  extension TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  modified_ns INTEGER NOT NULL,
  status TEXT NOT NULL,
  reason TEXT NOT NULL,
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title_id TEXT NOT NULL,
  title TEXT NOT NULL,
  directory_name TEXT NOT NULL
);
CREATE INDEX idx_legacy_archives_status ON archives(status,top_level);
CREATE INDEX idx_legacy_archives_source ON archives(connector,manga_id);`)
	if err != nil {
		return fmt.Errorf("create audit manifest schema: %w", err)
	}
	return nil
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
