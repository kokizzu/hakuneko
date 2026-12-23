package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

func TestFolderKeyNormalizesUnicodeAndDropsPunctuation(t *testing.T) {
	if got, want := folderKey("Café: First—Arc"), folderKey("Cafe\u0301 First Arc"); got != want {
		t.Fatalf("folder keys differ for canonically equivalent punctuation variants: %q != %q", got, want)
	}
	if folderKey("東京") == "" {
		t.Fatal("Unicode letters were removed from folder key")
	}
}

func TestResolveKomikuGodGameFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/god-game/", title: "Komik God Game", canonicalTitle: "Komik God Game", titleID: "title-god-game", directoryName: "komik-god-game"},
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/god-game-side-story/", title: "God Game Side Story", canonicalTitle: "God Game Side Story", titleID: "title-god-game-side-story", directoryName: "god-game-side-story"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Komiku", "God Game", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/god-game/" || titleID != "title-god-game" || title != "Komik God Game" || directory != "komik-god-game" {
		t.Fatalf("Komiku God Game folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact God Game bookmark", status, connector, mangaID, titleID, title, directory)
	}

	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("Komiku", "God Game Side Story", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/god-game-side-story/" || titleID != "title-god-game-side-story" {
		t.Fatalf("Komiku God Game side-story folder = status %q connector %q mangaID %q titleID %q; want the separate exact side-story bookmark", status, connector, mangaID, titleID)
	}
}

func TestResolveKomikuGakuenFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/gakuen-1-no-bishoujo-wa-x-x-eshi-no-ore-ni-horeteiru/", title: "Komik Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!?", canonicalTitle: "Komik Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!?", titleID: "title-gakuen-1", directoryName: "Komik Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!-"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Komiku", "Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!?", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/gakuen-1-no-bishoujo-wa-x-x-eshi-no-ore-ni-horeteiru/" || titleID != "title-gakuen-1" || title != "Komik Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!?" || directory != "Komik Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!-" {
		t.Fatalf("Komiku Gakuen folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Komiku", "Gakuen 1 no Bishoujo wa x x Eshi no Ore ni Horeteiru!? Side Story", index); status != "unknown-title" {
		t.Fatalf("Komiku Gakuen side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveKomikuToughFriendFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/is-it-tough-being-a-friend/", title: "Komik Is it Tough Being a Friend?", canonicalTitle: "Komik Is it Tough Being a Friend?", titleID: "title-tough-friend", directoryName: "Komik Is it Tough Being a Friend?"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Komiku", "Is it Tough Being a Friend?", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/is-it-tough-being-a-friend/" || titleID != "title-tough-friend" || title != "Komik Is it Tough Being a Friend?" || directory != "Komik Is it Tough Being a Friend?" {
		t.Fatalf("Komiku Tough Friend folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Komiku", "Is it Tough Being a Friend? Side Story", index); status != "unknown-title" {
		t.Fatalf("Komiku Tough Friend side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveKomikuYandereShinjaFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/isekai-de-haishin-katsudou-wo-shitara-tairyou-no-yandere-shinja-wo-umidashite-shimatta-ken/", title: "Komik Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken", canonicalTitle: "Komik Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken", titleID: "title-yandere-shinja", directoryName: "Komik Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Komiku", "Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/isekai-de-haishin-katsudou-wo-shitara-tairyou-no-yandere-shinja-wo-umidashite-shimatta-ken/" || titleID != "title-yandere-shinja" || title != "Komik Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken" || directory != "Komik Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken" {
		t.Fatalf("Komiku Yandere Shinja folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Komiku", "Isekai de Haishin Katsudou wo Shitara Tairyou no Yandere Shinja wo Umidashite Shimatta Ken Side Story", index); status != "unknown-title" {
		t.Fatalf("Komiku Yandere Shinja side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveKomikuIsekaiKiyoubinbodeFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "komiku", connectorName: "Komiku", mangaID: "/manga/isekai-ni-kita-boku-wa-kiyoubinbode-subaya-sa-tayorina-tabi-o-suru/", title: "Komik Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru", canonicalTitle: "Komik Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru", titleID: "19e9eef495b33f82937a590f4a40e516696a49491df72673c3c961814e822b61", directoryName: "Komik Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Komiku", "Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru", index)
	if status != "matched" || connector != "komiku" || mangaID != "/manga/isekai-ni-kita-boku-wa-kiyoubinbode-subaya-sa-tayorina-tabi-o-suru/" || titleID != "19e9eef495b33f82937a590f4a40e516696a49491df72673c3c961814e822b61" || title != "Komik Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru" || directory != "Komik Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru" {
		t.Fatalf("Komiku Isekai Kiyoubinbode folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Komiku", "Isekai ni Kita Boku wa Kiyoubinbode Subaya-sa Tayorina Tabi o Suru Side Story", index); status != "unknown-title" {
		t.Fatalf("Komiku Isekai Kiyoubinbode side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaHereExlossFolderToHxErosBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/dokyuu_hentai_hxeros/", title: "Dokyuu Hentai HxEros", canonicalTitle: "Dokyuu Hentai HxEros", titleID: "title-hxeros", directoryName: "Dokyuu Hentai HxEros"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaHere", "Dokyuu Hentai Exloss", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/dokyuu_hentai_hxeros/" || titleID != "title-hxeros" || title != "Dokyuu Hentai HxEros" || directory != "Dokyuu Hentai HxEros" {
		t.Fatalf("MangaHere Exloss folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing HxEros bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaHere", "Dokyuu Hentai Exloss Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaHere Exloss side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveManhuaUsFolderToExactMangaReadBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangaread", connectorName: "Mangaread", mangaID: "https://www.mangaread.org/manga/the-max-level-players-100th-regression/", title: "The Max-Level Player’s 100th Regression", canonicalTitle: "The Max-Level Player’s 100th Regression", titleID: "title-max-level-player", directoryName: "the-max-level-players-100th-regression"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("Manhua Us", "The Max-Level Player’s 100th Regression", index)
	if status != "matched" || connector != "mangaread" || mangaID != "https://www.mangaread.org/manga/the-max-level-players-100th-regression/" || titleID != "title-max-level-player" || title != "The Max-Level Player’s 100th Regression" || directory != "the-max-level-players-100th-regression" {
		t.Fatalf("Manhua Us exact title = status %q connector %q mangaID %q titleID %q title %q directory %q; want the exact existing MangaRead bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Manhua Us", "The Max-Level Player’s 100th Regression Side Story", index); status != "unknown-title" {
		t.Fatalf("Manhua Us side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaKakalotFunHonkaiFolderToExactMangaHereBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/honkai_impact_3rd_anti_entropy_invasion/", title: "Honkai Impact 3rd Anti Entropy Invasion", canonicalTitle: "Honkai Impact 3rd Anti Entropy Invasion", titleID: "title-honkai-anti-entropy", directoryName: "honkai-impact-3rd-anti-entropy-invasion"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/honkai_impact_3_valkyries_dining_escapades/", title: "Honkai Impact 3 Valkyries Dining Escapades", canonicalTitle: "Honkai Impact 3 Valkyries Dining Escapades", titleID: "title-honkai-valkyries", directoryName: "honkai-impact-3-valkyries-dining-escapades"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaKakalotFun", "Honkai Impact 3 - Anti-Entropy Invasion", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/honkai_impact_3rd_anti_entropy_invasion/" || titleID != "title-honkai-anti-entropy" || title != "Honkai Impact 3rd Anti Entropy Invasion" || directory != "honkai-impact-3rd-anti-entropy-invasion" {
		t.Fatalf("MangaKakalotFun Honkai Impact 3 - Anti-Entropy Invasion = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact MangaHere anti-entropy bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaKakalotFun", "Honkai Impact 3 - Valkyries Dining Escapades", index); status != "unknown-title" {
		t.Fatalf("MangaKakalotFun Valkyries Dining Escapades folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaKakalotFunHonkaiMoonShadowFolderToExactMangaHereBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/honkai_impact_3rd_moon_shadow/", title: "Honkai Impact 3rd Moon Shadow", canonicalTitle: "Honkai Impact 3rd Moon Shadow", titleID: "title-honkai-moon-shadow", directoryName: "honkai-impact-3rd-moon-shadow"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/honkai_impact_3rd_anti_entropy_invasion/", title: "Honkai Impact 3rd Anti Entropy Invasion", canonicalTitle: "Honkai Impact 3rd Anti Entropy Invasion", titleID: "title-honkai-anti-entropy", directoryName: "honkai-impact-3rd-anti-entropy-invasion"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaKakalotFun", "Honkai Impact 3 - Moon Shadow", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/honkai_impact_3rd_moon_shadow/" || titleID != "title-honkai-moon-shadow" || title != "Honkai Impact 3rd Moon Shadow" || directory != "honkai-impact-3rd-moon-shadow" {
		t.Fatalf("MangaKakalotFun Honkai Impact 3 - Moon Shadow = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact MangaHere Moon Shadow bookmark", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaKakalotFun", "Honkai Impact 3 - Anti-Entropy Invasion", index); status != "matched" {
		t.Fatalf("MangaKakalotFun Anti-Entropy Invasion status = %q; want exact alias to remain matched independently", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaKakalotFun", "Honkai Impact 3 - Valkyries Dining Escapades", index); status != "unknown-title" {
		t.Fatalf("MangaKakalotFun Valkyries Dining Escapades status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexAkame15FolderToExactMangaKatanaBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangakatana", connectorName: "Mangakatana", mangaID: "https://mangakatana.com/manga/akame-ga-kiru-1-5.24681", title: "Akame ga Kiru! 1.5", canonicalTitle: "Akame ga Kiru! 1.5", titleID: "title-akame-15", directoryName: "akame-ga-kiru-1-5"},
		{connector: "mangatown", connectorName: "MangaTown", mangaID: "/manga/akame_ga_kiru/", title: "Akame ga Kiru!", canonicalTitle: "Akame ga Kiru!", titleID: "title-akame-main", directoryName: "akame-ga-kiru"},
		{connector: "mangatown", connectorName: "MangaTown", mangaID: "/manga/akame_ga_kiru_zero/", title: "Akame ga Kiru! Zero", canonicalTitle: "Akame ga Kiru! Zero", titleID: "title-akame-zero", directoryName: "akame-ga-kiru-zero"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "Akame ga Kiru! 1.5", index)
	if status != "matched" || connector != "mangakatana" || mangaID != "https://mangakatana.com/manga/akame-ga-kiru-1-5.24681" || titleID != "title-akame-15" || title != "Akame ga Kiru! 1.5" || directory != "akame-ga-kiru-1-5" {
		t.Fatalf("MangaDex Akame ga Kiru! 1.5 = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact MangaKatana title", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Akame ga Kiru! Zero", index); status != "unknown-title" {
		t.Fatalf("MangaDex Akame ga Kiru! Zero folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexBJArchmageFolderToExactMangaKatanaBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangakatana", connectorName: "Mangakatana", mangaID: "https://mangakatana.com/manga/bj-archmage.26138", title: "BJ Archmage", canonicalTitle: "BJ Archmage", titleID: "title-bj-archmage", directoryName: "BJ Archmage"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "BJ Archmage", index)
	if status != "matched" || connector != "mangakatana" || mangaID != "https://mangakatana.com/manga/bj-archmage.26138" || titleID != "title-bj-archmage" || title != "BJ Archmage" || directory != "BJ Archmage" {
		t.Fatalf("MangaDex BJ Archmage = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing MangaKatana title", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "BJ Archmage Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaDex BJ Archmage side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexBonnouSaiyuukiFolderToExactMangaKatanaBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangakatana", connectorName: "Mangakatana", mangaID: "https://mangakatana.com/manga/bonnou%e2%98%86saiyuuki.25577", title: "Bonnou☆Saiyuuki", canonicalTitle: "Bonnou☆Saiyuuki", titleID: "5300b54b3c9db5e047dbe0bc9233fe1465a268c372277f4b5f788f36212a10f6", directoryName: "Bonnou☆Saiyuuki"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "Bonnou☆Saiyuuki", index)
	if status != "matched" || connector != "mangakatana" || mangaID != "https://mangakatana.com/manga/bonnou%e2%98%86saiyuuki.25577" || titleID != "5300b54b3c9db5e047dbe0bc9233fe1465a268c372277f4b5f788f36212a10f6" || title != "Bonnou☆Saiyuuki" || directory != "Bonnou☆Saiyuuki" {
		t.Fatalf("MangaDex Bonnou☆Saiyuuki = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing MangaKatana title", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Bonnou☆Saiyuuki Gaiden", index); status != "unknown-title" {
		t.Fatalf("MangaDex Bonnou☆Saiyuuki Gaiden folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexTatsumigaharaFolderToExactCanonicalBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangadex", connectorName: "MangaDex", mangaID: "https://mangadex.org/title/feb3e599-d4af-43cc-b7d3-564e7645776b", title: "tatsumigahara san no ai kara wa nigerarenai", canonicalTitle: "You Can't Escape From Tatsumigahara-san's Love", titleID: "title-tatsumigahara", directoryName: "You Can't Escape From Tatsumigahara-san's Love"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "Can't Escape From Tatsumigahara's Love", index)
	if status != "matched" || connector != "mangadex" || mangaID != "https://mangadex.org/title/feb3e599-d4af-43cc-b7d3-564e7645776b" || titleID != "title-tatsumigahara" || title != "tatsumigahara san no ai kara wa nigerarenai" || directory != "You Can't Escape From Tatsumigahara-san's Love" {
		t.Fatalf("MangaDex Tatsumigahara folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact canonical MangaDex source", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Tatsumigahara-san Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaDex Tatsumigahara side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexAstroKingFolderToExactBookmarkSource(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "mangadex", connectorName: "MangaDex", mangaID: "https://mangadex.org/title/e5b86815-b2f6-4f3e-a5ac-374a9423235f/astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem", title: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", canonicalTitle: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", titleID: "title-astro-king", directoryName: "astro-king-shoukan-yuusha"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "Astro King - Summoned as a Hero, I Turned Out to Be Low Rank, so I Made a Maid Harem!", index)
	if status != "matched" || connector != "mangadex" || mangaID != "https://mangadex.org/title/e5b86815-b2f6-4f3e-a5ac-374a9423235f/astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem" || titleID != "title-astro-king" || title != "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!" || directory != "astro-king-shoukan-yuusha" {
		t.Fatalf("MangaDex Astro King folder = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing MangaDex source", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Astro King Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaDex Astro King side-story folder status = %q; want unknown-title", status)
	}
}

func TestResolveMangaDexArcticColdWarFolderToExistingComicKBookmark(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "comick", connectorName: "ComicK", mangaID: "PJ8eH6C_", title: "Arctic Cold War", canonicalTitle: "Komik Frozen Frontiers", titleID: "title-frozen-frontiers", directoryName: "Arctic Cold War"},
	})

	status, _, connector, mangaID, titleID, title, directory := resolveArchiveIdentity("MangaDex", "Arctic Cold War", index)
	if status != "matched" || connector != "comick" || mangaID != "PJ8eH6C_" || titleID != "title-frozen-frontiers" || title != "Arctic Cold War" || directory != "Arctic Cold War" {
		t.Fatalf("MangaDex Arctic Cold War = status %q connector %q mangaID %q titleID %q title %q directory %q; want exact existing ComicK Frozen Frontiers source", status, connector, mangaID, titleID, title, directory)
	}

	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Frozen Frontiers Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaDex unrelated Frozen Frontiers side story status = %q; want unknown-title", status)
	}
}

func TestResolveArchiveIdentityReportsAmbiguousAndUnmatchedFolders(t *testing.T) {
	index := buildSourceIndex([]sourceRecord{
		{connector: "fixture", connectorName: "Manga Here", mangaID: "a", title: "Cafe\u0301: First", canonicalTitle: "Café: First", titleID: "title-a", directoryName: "cafe-first"},
		{connector: "fixture", connectorName: "Manga Here", mangaID: "b", title: "Duplicate", titleID: "title-b", directoryName: "duplicate"},
		{connector: "fixture", connectorName: "Manga Here", mangaID: "c", title: "Duplicate", titleID: "title-c", directoryName: "duplicate-2"},
		{connector: "isekaiscan", connectorName: "Isekaiscan", mangaID: "isekai-title", title: "The Exact Isekai Title", titleID: "title-isekai", directoryName: "the-exact-isekai-title"},
		{connector: "kisscomic", connectorName: "Kisscomic", mangaID: "comic-title", title: "The Exact Comic Title", titleID: "title-comic", directoryName: "the-exact-comic-title"},
		{connector: "mangak", connectorName: "MangaK", mangaID: "miss-mystic", title: "Miss Mystic", canonicalTitle: "Miss Mystic", titleID: "title-miss-mystic", directoryName: "miss-mystic"},
		{connector: "mangak", connectorName: "MangaK", mangaID: "other-manga", title: "Other Manga", canonicalTitle: "Other Manga", titleID: "title-other-manga", directoryName: "other-manga"},
		{connector: "mangaread", connectorName: "MangaRead", mangaID: "warrior-exiled", title: "A Warrior Exiled by the Hero and His Lover", canonicalTitle: "A Warrior Exiled by the Hero and His Lover", titleID: "title-warrior-exiled", directoryName: "a-warrior-exiled-by-the-hero-and-his-lover"},
		{connector: "mangaread", connectorName: "MangaRead", mangaID: "other-manga-read", title: "Other MangaRead Title", canonicalTitle: "Other MangaRead Title", titleID: "title-other-manga-read", directoryName: "other-mangaread-title"},
		{connector: "mangaread", connectorName: "MangaRead", mangaID: "https://www.mangaread.org/manga/chronicles-of-heavenly-demon-manhwa/", title: "CHRONICLES OF HEAVENLY DEMON", canonicalTitle: "CHRONICLES OF HEAVENLY DEMON", titleID: "title-chronicles-heavenly-demon", directoryName: "chronicles-of-heavenly-demon"},
		{connector: "mangatown", connectorName: "MangaTown", mangaID: "https://www.mangatown.com/manga/koko_wa_makasete_sakini_ike_wo_shitai_shinitagari_no_nozomanu_uchuu_gekokujou/", title: "\"Koko wa Makasete Sakini Ike!\" wo shitai Shinitagari no Nozomanu Uchuu Gekokujou", canonicalTitle: "\"Koko wa Makasete Sakini Ike!\" wo shitai Shinitagari no Nozomanu Uchuu Gekokujou", titleID: "title-koko", directoryName: "koko-wa-makasete"},
		{connector: "mangatown", connectorName: "MangaTown", mangaID: "other-mangatown-title", title: "Other MangaTown Title", canonicalTitle: "Other MangaTown Title", titleID: "title-other-mangatown", directoryName: "other-mangatown-title"},
		{connector: "mangatown", connectorName: "MangaTown", mangaID: "https://mangatown.com/manga/ansatsu_skill_de_isekai_saikyou/", title: "Ansatsu Skill de Isekai Saikyou", canonicalTitle: "Ansatsu Skill de Isekai Saikyou", titleID: "title-ansatsu-skill", directoryName: "ansatsu-skill-de-isekai-saikyou"},
		{connector: "xcomic", connectorName: "XComic", mangaID: "https://xcomic.net/source/2vawxm", title: "A Day With Rinko-chan", canonicalTitle: "A Day With Rinko-chan", titleID: "title-rinko", directoryName: "a-day-with-rinko-chan"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "https://www.mangahere.cc/manga/kissxsis/", title: "KissxSis", canonicalTitle: "KissxSis", titleID: "title-kissxsis", directoryName: "kissxsis"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "other-mangahere-title", title: "Other MangaHere Title", canonicalTitle: "Other MangaHere Title", titleID: "title-other-mangahere", directoryName: "other-mangahere-title"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/houkago_bitch_craft/", title: "Houkago Bitch Craft", canonicalTitle: "Houkago Bitch Craft", titleID: "title-houkago-bitch-craft", directoryName: "houkago-bitch-craft"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/medical_return/", title: "Medical Return", canonicalTitle: "Medical Return", titleID: "title-medical-return", directoryName: "medical-return"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/shinmai_ossan_bouken_sha_saikyou_paati_ni_shinu_hodo_kitae_rarete_muteki_ni_naru/", title: "Shinmai Ossan Bouken sha Saikyou paati ni shinu hodo kitae rarete Muteki ni naru", canonicalTitle: "Shinmai Ossan Bouken sha Saikyou paati ni shinu hodo kitae rarete Muteki ni naru", titleID: "title-shinmai-paati", directoryName: "shinmai-ossan-paati"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "/manga/shinmai_ossan_boukensha_saikyou_party_ni_shinu_hodo_kitaerarete_muteki_ni_naru/", title: "Shinmai Ossan Boukensha Saikyou Party ni Shinu Hodo Kitaerarete Muteki ni Naru", canonicalTitle: "Shinmai Ossan Boukensha Saikyou Party ni Shinu Hodo Kitaerarete Muteki ni Naru", titleID: "title-shinmai-party", directoryName: "shinmai-ossan-party"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "mushoku", title: "Mushoku Tensei Isekai Ittara Honki Dasu", canonicalTitle: "Mushoku Tensei: Isekai Ittara Honki Dasu", titleID: "title-mushoku", directoryName: "mushoku-tensei-isekai-ittara-honki-dasu"},
		{connector: "mangahere", connectorName: "MangaHere", mangaID: "mushoku-roxy", title: "Mushoku Tensei: Roxy is Serious", canonicalTitle: "Mushoku Tensei: Roxy is Serious", titleID: "title-mushoku-roxy", directoryName: "mushoku-tensei-roxy-is-serious"},
		{connector: "mangant", connectorName: "MangaNT", mangaID: "/manga/boys-abyss-32356", title: "Shounen no Abyss", canonicalTitle: "Shounen no Abyss", titleID: "title-boys-abyss", directoryName: "shounen-no-abyss"},
		{connector: "batoto", connectorName: "Batoto (by AnyACG)", mangaID: "/series/109915/tada-de-wa-dakaremasen", title: "Komik Tada de wa Dakaremasen", canonicalTitle: "Komik Tada de wa Dakaremasen", titleID: "title-tada-de-wa-dakaremasen", directoryName: "komik-tada-de-wa-dakaremasen"},
		{connector: "batoto", connectorName: "Batoto (by AnyACG)", mangaID: "/series/26511/the-ruler-of-the-land", title: "Yeolhyeol Gangho", canonicalTitle: "Yeolhyeol Gangho", titleID: "title-ruler-of-the-land", directoryName: "yeolhyeol-gangho"},
		{connector: "mangadot", connectorName: "MangaDot", mangaID: "https://mangadot.net/manga/64993", title: "A Saintess That Can't Be Exiled", canonicalTitle: "A Saintess That Can't Be Exiled", titleID: "title-saintess", directoryName: "a-saintess-that-cant-be-exiled"},
		{connector: "mangadot", connectorName: "MangaDot", mangaID: "https://mangadot.net/manga/80668", title: "Conception Colosseum!", canonicalTitle: "Conception Colosseum!", titleID: "title-conception-colosseum", directoryName: "conception-colosseum"},
		{connector: "kissmangain", connectorName: "Kissmangain", mangaID: "https://kissmanga.in/kissmanga/a-returners-magic-should-be-special-34545345/", title: "A Returner’s Magic Should Be Special", canonicalTitle: "A Returner’s Magic Should Be Special", titleID: "title-returners-magic", directoryName: "a-returners-magic-should-be-special"},
		{connector: "mangakatana", connectorName: "Mangakatana", mangaID: "evil-dragon", title: "An Evil Dragon That Was Sealed Away For 300 Years Became My Friend", canonicalTitle: "An Evil Dragon That Was Sealed Away For 300 Years Became My Friend", titleID: "title-evil-dragon", directoryName: "an-evil-dragon-that-was-sealed-away-for-300-years-became-my-friend"},
		{connector: "komikindo", connectorName: "KomikIndo", mangaID: "/manga/gachiakuta/", title: "Komik Gachiakuta Chapter 1", canonicalTitle: "Komik Gachiakuta Chapter 1", titleID: "title-komikindo-gachiakuta", directoryName: "komik-gachiakuta-chapter-1"},
		{connector: "komikindo", connectorName: "KomikIndo", mangaID: "/manga/gachiakuta-part-2/", title: "Gachiakuta Part 2", canonicalTitle: "Gachiakuta Part 2", titleID: "title-komikindo-gachiakuta-part-2", directoryName: "gachiakuta-part-2"},
		{connector: "mangadex", connectorName: "MangaDex", mangaID: "https://mangadex.org/title/30b68b83-d8cd-46c2-ad6c-e2eca355ab36/deathbound-dukes-daughter-and-the-seven-nobles", title: "Shini Yasui Koushaku Reijou to Shichi-nin no Kikoushi", canonicalTitle: "Shini Yasui Koushaku Reijou to Shichi-nin no Kikoushi", titleID: "title-deathbound", directoryName: "shini-yasui-koushaku-reijou-to-shichi-nin-no-kikoushi"},
		{connector: "mangadex", connectorName: "MangaDex", mangaID: "https://mangadex.org/title/078309e3-40cc-4584-822e-ad4577336d58", title: "Saikyou no Madoshi. Hisa ni Ya wo Ukete Shimatta no de Inaka no Eihei ni Naru", canonicalTitle: "Saikyou no Madoshi. Hisa ni Ya wo Ukete Shimatta no de Inaka no Eihei ni Naru", titleID: "title-strongest-wizard", directoryName: "saikyou-no-madoshi-hisa-ni-ya-wo-ukete-shimatta-no-de-inaka-no-eihei-ni-naru"},
		{connector: "mangakakalotfun", connectorName: "MangaKakalotFun", mangaID: "astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem", title: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", canonicalTitle: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", titleID: "title-astro-mangakakalot", directoryName: "astro-king"},
		{connector: "mangadex", connectorName: "MangaDex", mangaID: "https://mangadex.org/title/e5b86815-b2f6-4f3e-a5ac-374a9423235f/astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem", title: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", canonicalTitle: "Astro King: Shoukan Yuusha dakedo Kakyuu Nintei Sareta node Maid Harem o Tsukurimasu!", titleID: "title-astro-mangadex", directoryName: "astro-king"},
	})

	status, _, connector, mangaID, titleID, _, directory := resolveArchiveIdentity("Manga-HERE", "Cafe\u0301 First", index)
	if status != "matched" || connector != "fixture" || mangaID != "a" || titleID != "title-a" || directory != "cafe-first" {
		t.Fatalf("exact normalized source match = %q %q %q %q %q; want unique fixture source", status, connector, mangaID, titleID, directory)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Manga Here", "Duplicate", index); status != "ambiguous-title" {
		t.Fatalf("duplicate bookmark title status = %q; want ambiguous-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("_mixed", "Duplicate", index); status != "mixed-source" {
		t.Fatalf("mixed folder status = %q; want mixed-source", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Unregistered", "Duplicate", index); status != "unknown-connector" {
		t.Fatalf("unknown connector status = %q; want unknown-connector", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Manga Here", "Not Bookmarked", index); status != "unknown-title" {
		t.Fatalf("unknown title status = %q; want unknown-title", status)
	}
	for _, test := range []struct {
		connectorFolder string
		titleFolder     string
		wantConnector   string
	}{
		{connectorFolder: "IsekaiScan.to", titleFolder: "The Exact Isekai Title", wantConnector: "isekaiscan"},
		{connectorFolder: "ReadComicOnline.li (KissComic)", titleFolder: "The Exact Comic Title", wantConnector: "kisscomic"},
		{connectorFolder: "ReadWebtoons", titleFolder: "Miss Mystic", wantConnector: "mangak"},
		{connectorFolder: "MangaHasu", titleFolder: "A Warrior Exiled by the Hero and His Lover", wantConnector: "mangaread"},
		{connectorFolder: "MangaHere", titleFolder: "Chronicles of Heavenly Demon", wantConnector: "mangaread"},
		{connectorFolder: "MangaKakalotFun", titleFolder: "Chronicles of Heavenly Demon", wantConnector: "mangaread"},
		{connectorFolder: "MangaHasu", titleFolder: "An Evil Dragon That Was Sealed Away For 300 Years Became My Friend", wantConnector: "mangakatana"},
		{connectorFolder: "MangaDex", titleFolder: "\"Koko wa Makasete Sakini Ike!\" wo shitai Shinitagari no Nozomanu Uchuu Gekokujou", wantConnector: "mangatown"},
		{connectorFolder: "MangaDex", titleFolder: "A Day With Rinko-chan", wantConnector: "xcomic"},
		{connectorFolder: "MangaFreak", titleFolder: "KissxSis", wantConnector: "mangahere"},
		{connectorFolder: "MangaTown", titleFolder: "Mushoku Tensei - Isekai Ittara Honki Dasu", wantConnector: "mangahere"},
		{connectorFolder: "MangaNT", titleFolder: "Boy's Abyss", wantConnector: "mangant"},
		{connectorFolder: "Batoto (by AnyACG)", titleFolder: "Tada de wa Dakaremasen", wantConnector: "batoto"},
		{connectorFolder: "Batoto (by AnyACG)", titleFolder: "The Ruler of the Land", wantConnector: "batoto"},
		{connectorFolder: "MangaDex", titleFolder: "A Saintess That Can't Be Exiled", wantConnector: "mangadot"},
		{connectorFolder: "MangaDex", titleFolder: "Conception Colosseum!", wantConnector: "mangadot"},
		{connectorFolder: "MangaDex", titleFolder: "After School Bitchcraft", wantConnector: "mangahere"},
		{connectorFolder: "MangaHere", titleFolder: "A Returner's Magic Should Be Special", wantConnector: "kissmangain"},
		{connectorFolder: "MangaNelo", titleFolder: "Deathbound Duke's Daughter And Seven Noblemen", wantConnector: "mangadex"},
		{connectorFolder: "MangaNelo", titleFolder: "Medical Return", wantConnector: "mangahere"},
		{connectorFolder: "Manganato", titleFolder: "Deathbound Duke's Daughter And Seven Noblemen", wantConnector: "mangadex"},
		{connectorFolder: "MangaNT", titleFolder: "Shinmai Ossan Bouken-sha, Saikyou Paati Ni Shinu Hodo Kitae Rarete Muteki Ni Naru. (manga)", wantConnector: "mangahere"},
		{connectorFolder: "MangaKakalotFun", titleFolder: "Astro King - Summoned As A Hero, I Turned Out To Be Low Rank, So I Made A Maid Harem!", wantConnector: "mangakakalotfun"},
		{connectorFolder: "MangaHere", titleFolder: "Ansatsu Skill de Isekai Saikyou - Renkinjutsu to Ansatsujutsu o Kiwameta Ore wa, Sekai o Kage kara Shihai Suru", wantConnector: "mangatown"},
	} {
		status, _, connector, _, _, _, _ := resolveArchiveIdentity(test.connectorFolder, test.titleFolder, index)
		if status != "matched" || connector != test.wantConnector {
			t.Errorf("legacy connector folder %q = status %q, connector %q; want matched %q", test.connectorFolder, status, connector, test.wantConnector)
		}
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaNelo", "Medical Return", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/medical_return/" || titleID != "title-medical-return" {
		t.Fatalf("exact MangaNelo Medical Return folder = status %q connector %q mangaID %q titleID %q; want exact MangaHere source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaNelo", "Medical Return Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaNelo Medical Return side-story folder status = %q; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaHere", "Chronicles of Heavenly Demon", index)
	if status != "matched" || connector != "mangaread" || mangaID != "https://www.mangaread.org/manga/chronicles-of-heavenly-demon-manhwa/" || titleID != "title-chronicles-heavenly-demon" {
		t.Fatalf("exact MangaHere Chronicles of Heavenly Demon folder = status %q connector %q mangaID %q titleID %q; want exact MangaRead source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaKakalotFun", "Chronicles of Heavenly Demon Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaKakalotFun Chronicles of Heavenly Demon side-story folder status = %q; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaNT", "Shinmai Ossan Bouken-sha, Saikyou Paati Ni Shinu Hodo Kitae Rarete Muteki Ni Naru. (manga)", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/shinmai_ossan_bouken_sha_saikyou_paati_ni_shinu_hodo_kitae_rarete_muteki_ni_naru/" || titleID != "title-shinmai-paati" {
		t.Fatalf("exact MangaNT Shinmai folder = status %q connector %q mangaID %q titleID %q; want exact MangaHere source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaNT", "Shinmai Ossan Bouken-sha, Saikyou Paati Ni Shinu Hodo Kitae Rarete Muteki Ni Naru. (manga) Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaNT Shinmai side-story folder status = %q; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaKakalotFun", "Astro King - Summoned As A Hero, I Turned Out To Be Low Rank, So I Made A Maid Harem!", index)
	if status != "matched" || connector != "mangakakalotfun" || mangaID != "astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem" || titleID != "title-astro-mangakakalot" {
		t.Fatalf("exact Astro King archive folder = status %q connector %q mangaID %q titleID %q; want exact MangaKakalotFun source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaKakalotFun", "Astro King - Summoned As A Hero, I Turned Out To Be Low Rank, So I Made A Maid Harem! Side Story", index); status != "unknown-title" {
		t.Fatalf("Astro King side-story folder status = %q; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaHere", "Ansatsu Skill de Isekai Saikyou - Renkinjutsu to Ansatsujutsu o Kiwameta Ore wa, Sekai o Kage kara Shihai Suru", index)
	if status != "matched" || connector != "mangatown" || mangaID != "https://mangatown.com/manga/ansatsu_skill_de_isekai_saikyou/" || titleID != "title-ansatsu-skill" {
		t.Fatalf("exact MangaHere Ansatsu Skill folder = status %q connector %q mangaID %q titleID %q; want exact MangaTown source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaHere", "Ansatsu Skill de Isekai Saikyou - Renkinjutsu to Ansatsujutsu o Kiwameta Ore wa, Sekai o Kage kara Shihai Suru Side Story", index); status != "unknown-title" {
		t.Fatalf("Ansatsu Skill side-story folder status = %q; want unknown-title", status)
	}
	for _, connectorFolder := range []string{"MangaNelo", "Manganato"} {
		status, _, connector, mangaID, titleID, _, _ := resolveArchiveIdentity(connectorFolder, "Deathbound Duke's Daughter And Seven Noblemen", index)
		if status != "matched" || connector != "mangadex" || mangaID != "https://mangadex.org/title/30b68b83-d8cd-46c2-ad6c-e2eca355ab36/deathbound-dukes-daughter-and-the-seven-nobles" || titleID != "title-deathbound" {
			t.Errorf("exact %s Deathbound folder = status %q connector %q mangaID %q titleID %q; want exact MangaDex source", connectorFolder, status, connector, mangaID, titleID)
		}
		if status, _, _, _, _, _, _ := resolveArchiveIdentity(connectorFolder, "Deathbound Duke's Daughter And Seven Noblemen Side Story", index); status != "unknown-title" {
			t.Errorf("%s Deathbound side-story folder status = %q; want unknown-title", connectorFolder, status)
		}
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaNelo", "The Strongest Wizard Becomes A Countryside Guardsman After Taking An Arrow To The Knee", index)
	if status != "matched" || connector != "mangadex" || mangaID != "https://mangadex.org/title/078309e3-40cc-4584-822e-ad4577336d58" || titleID != "title-strongest-wizard" {
		t.Fatalf("exact MangaNelo Strongest Wizard folder = status %q connector %q mangaID %q titleID %q; want exact MangaDex source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaNelo", "The Strongest Wizard Becomes A Countryside Guardsman After Taking An Arrow To The Knee Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaNelo Strongest Wizard side-story folder status = %q; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("ReadWebtoons", "Other Manga", index); status != "unknown-title" {
		t.Fatalf("title-scoped ReadWebtoons alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaHasu", "Other MangaRead Title", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaHasu alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaHasu", "An Evil Dragon That Was Sealed Away For 300 Years Became My Friend Part 2", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaHasu alias status = %q for unrelated series; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Other MangaTown Title", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaDex alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaFreak", "Other MangaHere Title", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaFreak alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaTown", "Mushoku Tensei Roxy is Serious", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaTown alias status = %q for related but different title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaNT", "Boy's Abyss: Different Series", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaNT alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Batoto (by AnyACG)", "Tada de wa Dakaremasen Side Story", index); status != "unknown-title" {
		t.Fatalf("title-scoped Batoto alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("Batoto (by AnyACG)", "The Ruler of the Land Remastered", index); status != "unknown-title" {
		t.Fatalf("title-scoped Batoto alias status = %q for remastered edition; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "A Saintess That Can't Be Exiled Side Story", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaDex alias status = %q for unrelated title; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "Conception Colosseum! Side Story", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaDex Conception alias status = %q for a side story; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("MangaDex", "After School Bitchcraft", index)
	if status != "matched" || connector != "mangahere" || mangaID != "/manga/houkago_bitch_craft/" || titleID != "title-houkago-bitch-craft" {
		t.Fatalf("exact MangaDex After School Bitchcraft folder = status %q connector %q mangaID %q titleID %q; want existing MangaHere source", status, connector, mangaID, titleID)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaDex", "After School Bitchcraft Side Story", index); status != "unknown-title" {
		t.Fatalf("MangaDex After School Bitchcraft side-story folder status = %q; want unknown-title", status)
	}
	if status, _, _, _, _, _, _ := resolveArchiveIdentity("MangaHere", "A Returner's Magic Should Be Special Side Story", index); status != "unknown-title" {
		t.Fatalf("title-scoped MangaHere alias status = %q for unrelated title; want unknown-title", status)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("KomikIndo", "Gachiakuta", index)
	if status != "matched" || connector != "komikindo" || mangaID != "/manga/gachiakuta/" || titleID != "title-komikindo-gachiakuta" {
		t.Fatalf("exact KomikIndo Gachiakuta folder = status %q connector %q mangaID %q titleID %q; want exact KomikIndo source", status, connector, mangaID, titleID)
	}
	status, _, connector, mangaID, titleID, _, _ = resolveArchiveIdentity("KomikIndo", "Gachiakuta Part 2", index)
	if status != "matched" || connector != "komikindo" || mangaID != "/manga/gachiakuta-part-2/" || titleID != "title-komikindo-gachiakuta-part-2" {
		t.Fatalf("KomikIndo sequel folder = status %q connector %q mangaID %q titleID %q; want exact sequel source", status, connector, mangaID, titleID)
	}
}

func TestAuditWritesReadOnlyMatchManifestAndRefusesOverwrite(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	databasePath := filepath.Join(base, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "fixture", ConnectorName: "Manga Here", MangaID: "unique", Title: "Café: First"},
		{Connector: "fixture", ConnectorName: "Manga Here", MangaID: "duplicate-a", Title: "Duplicate"},
		{Connector: "fixture", ConnectorName: "Manga Here", MangaID: "duplicate-b", Title: "Duplicate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	databaseBefore, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(base, "legacy")
	for _, relative := range []string{
		filepath.Join("Manga-HERE", "Cafe\u0301 First", "Ch.1.cbz"),
		filepath.Join("Manga Here", "Duplicate", "Ch.1.zip"),
		filepath.Join("Unknown", "Series", "Ch.1.cbr"),
		filepath.Join("_mixed", "Series", "Ch.1.rar"),
	} {
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	manifestPath := filepath.Join(base, "audit", "manifest.sqlite")
	result, err := audit(ctx, databasePath, root, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalFiles != 4 || result.ArchiveFiles != 4 || result.Matched != 1 || result.Unmatched["ambiguous-title"] != 1 || result.Unmatched["unknown-connector"] != 1 || result.Unmatched["mixed-source"] != 1 {
		t.Fatalf("audit summary = %+v; want one exact match and three separately classified blocked files", result)
	}
	if len(result.Samples) != 3 || result.Samples[0].Path == "" || result.Samples[0].Status == "" {
		t.Fatalf("audit mismatch samples = %+v; want visible paths and categories", result.Samples)
	}
	report, err := reportManifest(ctx, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.State != "complete" || report.ArchiveFiles != 4 || report.Unmatched["unknown-connector"] != 1 {
		t.Fatalf("read-only report = %+v; want the completed four-archive manifest summary", report)
	}
	var unknownConnector *folderStatusReport
	for i := range report.BlockedByFolder {
		group := &report.BlockedByFolder[i]
		if group.TopLevel == "Unknown" && group.Status == "unknown-connector" {
			unknownConnector = group
			break
		}
	}
	if unknownConnector == nil || unknownConnector.Count != 1 || len(unknownConnector.Samples) != 1 || unknownConnector.Samples[0].Path != filepath.Join("Unknown", "Series", "Ch.1.cbr") {
		t.Fatalf("unknown connector report = %+v; want count and a relative source path sample", unknownConnector)
	}
	manifest, err := sql.Open("sqlite", manifestPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer manifest.Close()
	var matchedDirectory string
	if err := manifest.QueryRow(`SELECT directory_name FROM archives WHERE status='matched'`).Scan(&matchedDirectory); err != nil {
		t.Fatal(err)
	}
	if matchedDirectory != "Café- First" {
		t.Fatalf("matched canonical directory = %q; want Café- First", matchedDirectory)
	}

	databaseAfter, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if databaseBefore.Size() != databaseAfter.Size() || !databaseBefore.ModTime().Equal(databaseAfter.ModTime()) {
		t.Fatal("read-only archive audit changed the live library database")
	}
	if _, err := audit(ctx, databasePath, root, manifestPath); err == nil {
		t.Fatal("audit accepted an existing manifest path; want overwrite refusal")
	}
}

func TestAuditManifestMustStayOutsideArchiveRoot(t *testing.T) {
	root := t.TempDir()
	if !pathWithinRoot(filepath.Join(root, "nested", "manifest.sqlite"), root) {
		t.Fatal("manifest nested in source root was not detected")
	}
	if pathWithinRoot(filepath.Join(filepath.Dir(root), "manifest.sqlite"), root) {
		t.Fatal("manifest outside source root was detected as nested")
	}
}
