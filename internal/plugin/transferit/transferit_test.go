package transferit

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	open1 = "AAAAAAAAAAA1"
	lock1 = "AAAAAAAAAAA2"
)

// named makes the attributes and the key of a node.
func named(name string, size int) (at, key string) {
	k := make([]byte, size)
	k[0] = 7
	plain := []byte(`MEGA{"n":"` + name + `"}`)
	plain = append(plain, make([]byte, (16-len(plain)%16)%16)...)
	block, _ := aes.NewCipher(k[:16]) // the second half of a file key is zero here: folding changes nothing
	cipher.NewCBCEncrypter(block, make([]byte, 16)).CryptBlocks(plain, plain)
	return base64.RawURLEncoding.EncodeToString(plain), base64.RawURLEncoding.EncodeToString(k)
}

func fake(t *testing.T) *Hoster {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL + "/cs"
	n := func(id, parent, name string, typ, size int) string {
		at, key := named(name, map[int]int{0: 32, 1: 16}[typ])
		return fmt.Sprintf(`{"h":%q,"p":%q,"t":%d,"a":%q,"k":%q,"s":%d}`, id, parent, typ, at, key, size)
	}
	list := `[{"f":[` + n("ROOT0000", "", "x", 1, 0) + `,` + n("DIR00000", "ROOT0000", "sub", 1, 0) + `,` +
		n("FILE0001", "ROOT0000", "a.flac", 0, 5) + `,` + n("FILE0002", "DIR00000", "b.flac", 0, 6) + `]}]`
	s.Handle("POST /cs", func(w http.ResponseWriter, r *http.Request) {
		var cmds []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&cmds)
		x, pw := r.URL.Query().Get("x"), r.URL.Query().Get("pw")
		if x == "" {
			x, _ = cmds[0]["xh"].(string)
		}
		answer := map[string]string{"f": list, "g": `[{"g":"https://mega.example/dl","s":5}]`, "xi": `[{"t":"TXkgZmlsZXM"}]`}[cmds[0]["a"].(string)]
		switch {
		case x != open1 && x != lock1:
			answer = "[-9]"
		case x == lock1 && cmds[0]["a"] != "xi" && pw != passwordHash(lock1, "secret"):
			answer = "-14"
		}
		_, _ = w.Write([]byte(answer))
	})
	return h
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://transfer.it/t/3AU1yVllQT4S":          {true, true},
		"https://transfer.it/t/3AU1yVllQT4S#qF0F0Z4B": {true, false},
		"https://transfer.it/start":                   {false, false},
		"https://mytransfer.it/t/3AU1yVllQT4S":        {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestListThenResolve(t *testing.T) {
	h := fake(t)
	ctx := context.Background()
	l, err := h.List(ctx, "https://transfer.it/t/"+open1, "", nil)
	if err != nil || l.Name != "My files" || len(l.Files) != 2 || l.Files[0].Name != "a.flac" || l.Files[0].Dir != "" || l.Files[1].Dir != "sub" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if d, err := h.Resolve(ctx, l.Files[0].URL, "", nil); err != nil || d.URL != "https://mega.example/dl" || d.Filename != "a.flac" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, l.Files[1].URL); err != nil || info.Name != "b.flac" || info.Size != 6 {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if _, err := h.List(ctx, "https://transfer.it/t/AAAAAAAAAAA9", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("dead: %v", err)
	}
}

func TestPassword(t *testing.T) {
	h := fake(t)
	ctx := context.Background()
	for _, pw := range []string{"", "wrong"} {
		if _, err := h.List(ctx, "https://transfer.it/t/"+lock1, pw, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", pw, err)
		}
	}
	l, err := h.List(ctx, "https://transfer.it/t/"+lock1, "secret", nil)
	if err != nil || len(l.Files) != 2 {
		t.Fatalf("with the password = %+v, %v", l, err)
	}
	if _, err := h.Resolve(ctx, l.Files[0].URL, "secret", nil); err != nil {
		t.Errorf("Resolve: %v", err)
	}
	if info, err := h.Check(ctx, l.Files[0].URL); err != nil || info.Online != plugin.Online {
		t.Errorf("Check = %+v, %v", info, err)
	}
}
