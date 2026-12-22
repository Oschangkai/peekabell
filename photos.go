package main

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/Oschangkai/peekabell/internal/search"
)

// Keep the supplied URL intact, including any watermark and query parameters.
func photoKey(raw string) (string, int) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", 0
	}
	if strings.HasSuffix(u.Hostname(), "."+nestDomain) {
		base, size, _ := strings.Cut(u.Path, "!")
		switch size {
		case "400x300.jpg":
			return u.Host + base, 1
		case "1000x.water2.jpg":
			return u.Host + base, 3
		case "":
			return u.Host + base, 2
		}
	}
	return raw, 2
}

type album struct {
	urls  []string
	index map[string]int
}

func (a *album) add(raw string) {
	raw = strings.TrimSpace(raw)
	key, quality := photoKey(raw)
	if key == "" {
		return
	}
	if i, ok := a.index[key]; ok {
		if _, old := photoKey(a.urls[i]); quality > old {
			a.urls[i] = raw
		}
		return
	}
	if a.index == nil {
		a.index = make(map[string]int)
	}
	a.index[key] = len(a.urls)
	a.urls = append(a.urls, raw)
}

func (a *album) image(v any) {
	switch x := v.(type) {
	case string:
		a.add(x)
	case []any:
		for _, item := range x {
			a.image(item)
		}
	case map[string]any:
		before := len(a.urls)
		a.image(x["contentUrl"])
		if len(a.urls) == before {
			a.image(x["url"])
		}
	}
}

// JSON-LD can contain unrelated collections such as the publisher's logo.
func (a *album) visit(v any) {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			a.visit(item)
		}
	case map[string]any:
		var candidate album
		candidate.image(x["image"])
		if len(candidate.urls) > len(a.urls) {
			*a = candidate
		}
		for _, item := range x {
			a.visit(item)
		}
	}
}

func (a *album) parse(js string) {
	var v any
	if json.Unmarshal([]byte(js), &v) == nil {
		a.visit(v)
	}
}

func (a *album) previews(doc *goquery.Document) {
	var preview album
	doc.Find(".album img").Each(func(_ int, s *goquery.Selection) {
		raw := s.AttrOr("data-src", "")
		src := s.AttrOr("src", "")
		key, quality := photoKey(raw)
		if k, q := photoKey(src); key == "" || (key == k && q > quality) {
			raw = src
		}
		preview.add(raw)
	})
	if len(preview.urls) > len(a.urls) || len(preview.urls) == 1 && len(a.urls) == 1 {
		*a, preview = preview, *a
	}
	for _, raw := range preview.urls {
		key, _ := photoKey(raw)
		if _, ok := a.index[key]; ok {
			a.add(raw)
		}
	}
}

// A list cover or a partial detail response must not replace a cached album.
func mergePhotos(l *search.Listing, old search.Listing) {
	if len(old.Photos) == 0 {
		return
	}
	if len(l.Photos) == 0 || !l.HasAlbum && old.DetailAt != 0 {
		l.Photos = old.Photos
		return
	}
	if len(l.Photos) == 1 && old.DetailAt != 0 {
		key, quality := photoKey(l.Photos[0])
		if quality == 1 {
			for _, raw := range old.Photos {
				if k, q := photoKey(raw); k == key && (q > quality || len(old.Photos) > 1) {
					l.Photos = old.Photos
					return
				}
			}
		}
	}
}
