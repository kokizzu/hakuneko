package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaHereChapterListUsesAdultCookieAndCurrentChapterSelector(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "isAdult=1" {
			t.Errorf("Cookie header = %q, want isAdult=1", r.Header.Get("Cookie"))
		}
		_, _ = fmt.Fprint(w, `<div id="chapterlist"><ul><li><a href="/manga/example/c002/">Chapter 2<span>new</span></a></li></ul></div>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangahere", base: server.URL, kind: "mangahere", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangahere", MangaID: "/manga/example/", Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), testHTTPClient(server), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != server.URL+"/manga/example/c002/" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestMangaHereAdapterResolvesPackedPageURLsWithoutLiteralKey(t *testing.T) {
	const packedPageResponse = `eval(function(p,a,c,k,e,d){e=function(c){return(c<a?"":e(parseInt(c/a)))+((c=c%a)>35?String.fromCharCode(c+29):c.toString(36))};if(!''.replace(/^/,String)){while(c--)d[e(c)]=k[c]||e(c);k=[function(e){return d[e]}];e=function(){return'\\w+'};c=1;};while(c--)if(k[c])p=p.replace(new RegExp('\\\\b'+e(c)+'\\\\b','g'),k[c]);return p;}('g a(){2 c="//5.8.7/6/9/4/b.0/3";2 1=["/k.e","/l.e"];f(2 i=0;i<1.j;i++){h(i==0){1[i]="//5.8.7/6/9/4/b.0/3"+1[i];o}1[i]=c+1[i]}n 1}2 d;d=a();m=p;',26,26,'|pvalue|var|compressed|29452|zjcdn|store|org|mangahere|manga|dm5imagefun|931|pix||jpg|for|function|if||length|n000|n001|currentimageid|return|continue|19395055'.split('|'),0,{}))`

	var requestedPages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha/c1/1.html":
			_, _ = fmt.Fprint(w, `<script>var chapterid=12; var imagecount=2;</script>`)
		case "/manga/alpha/c1/chapterfun.ashx":
			if r.URL.Query().Get("key") != "" {
				t.Errorf("key query = %q, want blank when the page omits a literal guidkey", r.URL.Query().Get("key"))
			}
			requestedPages = append(requestedPages, r.URL.Query().Get("page"))
			if r.URL.Query().Get("page") == "1" {
				_, _ = fmt.Fprint(w, packedPageResponse)
				return
			}
			_, _ = fmt.Fprint(w, `d[0] = 'https://cdn.example/page2.jpg';`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangahere", base: server.URL, kind: "mangahere", defaultLanguage: "en"}
	chapter := Chapter{ID: server.URL + "/manga/alpha/c1/1.html"}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapter)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(requestedPages), "[1 2]"; got != want {
		t.Fatalf("requested page indexes = %s, want %s", got, want)
	}
	if len(pages) != 2 || pages[0].URL != "http://zjcdn.mangahere.org/store/manga/29452/931.0/compressed/n000.jpg" || pages[1].URL != "https://cdn.example/page2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}
