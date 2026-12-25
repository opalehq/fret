package icloud

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const link = "https://www.icloud.com/iclouddrive/00ehXImzPdj4hJ3W-lC2PVOKQ#Some_name"

func TestMatch(t *testing.T) {
	h := New(nil)
	for l, want := range map[string]bool{
		link: true,
		"https://icloud.com/iclouddrive/00ehXImzPdj4hJ3W-lC2PVOKQ": true,
		"https://www.icloud.com/iclouddrive":                       false,
		"https://www.icloud.com/keynote/00ehXImzPdj4hJ3W-lC2PVOKQ": false,
		"https://noticloud.com/iclouddrive/00ehXImzPdj4hJ3W-lC2PV": false,
	} {
		u, _ := url.Parse(l)
		if h.Match(u) != want {
			t.Errorf("%s: want %v", l, want)
		}
	}
}

func TestFile(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	const route = "POST /database/1/com.apple.cloudkit/production/public/records/resolve"
	ctx := context.Background()
	s.Reply(route, plugintest.Reply{Body: `{"results":[{"share":{"publicPermission":"READ_ONLY"},"rootRecord":{"recordType":"content","fields":{
		"encryptedBasename":{"value":"R0VTTEEzX0FMTA=="},"extension":{"value":"csv"},
		"fileContent":{"value":{"size":24,"downloadURL":"https://cvws.example/B/x/${f}?o=1"}}}}}]}`})
	d, err := h.Resolve(ctx, link, "", nil)
	if err != nil || d.Filename != "GESLA3_ALL.csv" || d.Size != 24 || d.URL != "https://cvws.example/B/x/GESLA3_ALL.csv?o=1" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	for body, kind := range map[string]plugin.ErrorKind{
		`{"results":[{"serverErrorCode":"NOT_FOUND"}]}`:                                                    plugin.ErrOffline,
		`{"results":[{"share":{"publicPermission":"NONE"}}]}`:                                              plugin.ErrUnsupported,
		`{"results":[{"share":{"publicPermission":"READ_ONLY"},"rootRecord":{"recordType":"structure"}}]}`: plugin.ErrUnsupported,
		`{"results":[{"serverErrorCode":"THROTTLED"}]}`:                                                    plugin.ErrTemporary,
	} {
		s.Reply(route, plugintest.Reply{Body: body})
		if _, err := h.Resolve(ctx, link, "", nil); plugin.KindOf(err) != kind {
			t.Errorf("%s: %v", body, err)
		}
	}
}
