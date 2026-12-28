package tracker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/torrent"
)

func TestAnnouncerPromotesWorkingTracker(t *testing.T) {
	var calls []string
	server := func(name, body string) bencode.BencodeString {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, name)
			w.Write([]byte(body))
		}))
		t.Cleanup(s.Close)
		return bencode.BencodeString(s.URL)
	}
	const ok, ko = "d8:intervali60e5:peers0:e", "d14:failure reason2:noe"
	m := &torrent.TorrentMetadata{AnnounceList: bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]{
		{server("a", ko), server("b", ko)},
		{server("c", ok)},
	}}
	a, _ := NewAnnouncer(m)
	for range 2 {
		if _, err := a.Announce(context.Background(), validRequest()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"a", "b", "c", "c"}; !slices.Equal(calls, want) {
		t.Fatalf("got calls %v, want %v", calls, want)
	}
}
