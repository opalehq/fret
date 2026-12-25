package webshare

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func ok(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><response><status>OK</status>` + body + `<app_version>30</app_version></response>`
}

func fatal(code, msg string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><response><status>FATAL</status><code>` + code + `</code><message>` + msg + `</message></response>`
}

// Expected values computed with "openssl passwd -1".
func TestMD5Crypt(t *testing.T) {
	for _, c := range [][3]string{
		{"pässword-longer-than-16-bytes", "abcdefgh", "$1$abcdefgh$Mm9UUkM7.Eg8bPnpUvOpc."},
		{"a", "xy", "$1$xy$93sbPXpiY9Sa7GrWxhkre0"},
	} {
		if got := md5Crypt([]byte(c[0]), []byte(c[1])); got != c[2] {
			t.Errorf("md5Crypt(%q, %q) = %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://webshare.cz/#/file/js5o13Fx6v/debian-iso": {true, false},
		"https://webshare.cz/file/js5o13Fx6v":              {true, false},
		"https://en.webshare.cz/#/file/js5o13Fx6v":         {true, false},
		"https://webshare.cz/#/folder/Ab12/name":           {true, true},
		"https://webshare.cz/#/search?what=x":              {false, false},
		"https://webshare.cz/":                             {false, false},
		"https://example.com/file/js5o13Fx6v":              {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

// fake serves a public file, a protected one (password "open"), a dead one, and the account me/pw.
func fake(t *testing.T) (*Hoster, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	info := func(w http.ResponseWriter, r *http.Request, method, body string) {
		switch id := r.PostForm.Get("ident"); {
		case id == "gone":
			_, _ = w.Write([]byte(fatal(method+"_FATAL_1", "File not found.")))
		case id == "locked" && r.PostForm.Get("password") != digest("open", "salty"):
			code := map[string]string{"FILE_INFO": "FILE_INFO_FATAL_2", "FILE_LINK": "FILE_LINK_FATAL_3"}[method]
			_, _ = w.Write([]byte(fatal(code, "Incorrect password.")))
		case id == "busy" && method == "FILE_LINK":
			_, _ = w.Write([]byte(fatal("FILE_LINK_FATAL_5", "Too many running downloads on too many devices.")))
		default:
			_, _ = w.Write([]byte(body))
		}
	}
	s.Handle("POST /api/file_info/", func(w http.ResponseWriter, r *http.Request) {
		info(w, r, "FILE_INFO", ok(`<name>a &amp; b.iso</name><size>232783872</size><password>0</password><removed>0</removed>`))
	})
	s.Handle("POST /api/file_link/", func(w http.ResponseWriter, r *http.Request) {
		info(w, r, "FILE_LINK", ok(`<link>https://free.example/`+r.PostForm.Get("wst")+`</link>`))
	})
	s.Reply("POST /api/file_password_salt/", plugintest.Reply{Body: ok(`<salt>salty</salt>`)})
	s.Reply("POST /api/salt/", plugintest.Reply{Body: ok(`<salt>abcdefgh</salt>`)})
	s.Handle("POST /api/login/", func(w http.ResponseWriter, r *http.Request) {
		if r.PostForm.Get("password") != digest("pw", "abcdefgh") {
			_, _ = w.Write([]byte(fatal("LOGIN_FATAL_1", "Incorrect password.")))
			return
		}
		_, _ = w.Write([]byte(ok(`<token>TOK</token>`)))
	})
	s.Handle("POST /api/user_data/", func(w http.ResponseWriter, r *http.Request) {
		if r.PostForm.Get("wst") != "TOK" {
			_, _ = w.Write([]byte(fatal("GET_USER_DATA_1", "Access denied.")))
			return
		}
		_, _ = w.Write([]byte(ok(`<username>me</username><vip>1</vip><vip_until>2032-05-01 10:00:00</vip_until>`)))
	})
	return h, s
}

func TestFree(t *testing.T) {
	h, _ := fake(t)
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://webshare.cz/#/file/abc/x", "", nil)
	if err != nil || d.URL != "https://free.example/" || d.Filename != "a & b.iso" || d.Size != 232783872 || !d.NoRanges || d.MaxSegments != 1 {
		t.Fatalf("free = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://webshare.cz/#/file/abc"); err != nil || info.Online != plugin.Online || info.Size != 232783872 {
		t.Errorf("check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://webshare.cz/#/file/gone"); err != nil || info.Online != plugin.Offline {
		t.Errorf("check dead = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://webshare.cz/#/file/locked"); err != nil || info.Online != plugin.Online {
		t.Errorf("check protected = %+v, %v", info, err)
	}
	for id, want := range map[string]plugin.ErrorKind{"gone": plugin.ErrOffline, "locked": plugin.ErrPassword, "busy": plugin.ErrWait} {
		if _, err := h.Resolve(ctx, "https://webshare.cz/#/file/"+id, "", nil); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", id, err, want)
		}
	}
	if d, err := h.Resolve(ctx, "https://webshare.cz/#/file/locked", "open", nil); err != nil || d.URL == "" {
		t.Errorf("protected = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://webshare.cz/#/file/locked", "wrong", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("wrong password: %v", err)
	}
	// The password of a shipment is offered to files that have none.
	if _, err := h.Resolve(ctx, "https://webshare.cz/#/file/abc", "open", nil); err != nil {
		t.Errorf("useless password: %v", err)
	}
}

func TestAccount(t *testing.T) {
	h, s := fake(t)
	ctx := context.Background()
	acc := plugin.Account{Login: "me", APIKey: "pw"}
	st, err := h.AccountInfo(ctx, acc)
	if err != nil || !st.Premium || st.Username != "me" || st.ExpiresAt.Year() != 2032 {
		t.Fatalf("account = %+v, %v", st, err)
	}
	h.sessions["me\npw"] = "old" // forgotten by the service: signs in again by itself
	d, err := h.Resolve(ctx, "https://webshare.cz/#/file/abc", "", &acc)
	if err != nil || d.URL != "https://free.example/TOK" || d.NoRanges || d.MaxSegments != 0 {
		t.Errorf("premium = %+v, %v", d, err)
	}
	if _, err := h.AccountInfo(ctx, plugin.Account{Login: "me", APIKey: "no"}); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("refused: %v", err)
	}
	s.Reply("POST /api/user_data/", plugintest.Reply{Body: ok(`<username>me</username><vip>0</vip><vip_until></vip_until>`)})
	if st, err := h.AccountInfo(ctx, acc); err != nil || st.Premium {
		t.Errorf("without VIP = %+v, %v", st, err)
	}
	s.Reply("POST /api/salt/", plugintest.Reply{Body: fatal("SALT_FATAL_1", "User not found.")})
	if _, err := h.AccountInfo(ctx, plugin.Account{Login: "who", APIKey: "pw"}); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("unknown user: %v", err)
	}
}

func TestList(t *testing.T) {
	h, s := fake(t)
	s.Handle("POST /api/folder/", func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString(`<name>Disks</name><total>131</total>`)
		if r.PostForm.Get("offset") == "0" {
			b.WriteString(`<folder><ident>sub</ident><name>Old</name><size>5</size></folder>`)
			for i := range 99 {
				fmt.Fprintf(&b, `<file><ident>f%d</ident><name>%d.iso</name><size>10</size></file>`, i, i)
			}
		} else {
			for i := 99; i < 130; i++ {
				fmt.Fprintf(&b, `<file><ident>f%d</ident><name>%d.iso</name><size>10</size></file>`, i, i)
			}
		}
		_, _ = w.Write([]byte(ok(b.String())))
	})
	l, err := h.List(context.Background(), "https://webshare.cz/#/folder/abc", "", nil)
	if err != nil || l.Name != "Disks" || len(l.Files) != 131 {
		t.Fatalf("list = %s, %d files, %v", l.Name, len(l.Files), err)
	}
	if e := l.Files[0]; !e.Folder || e.Name != "Old" || e.URL != h.Base+"/#/folder/sub" {
		t.Errorf("subfolder = %+v", e)
	}
	if e := l.Files[1]; e.Folder || e.URL != h.Base+"/#/file/f0" || e.Size != 10 {
		t.Errorf("file = %+v", e)
	}
	s.Reply("POST /api/folder/", plugintest.Reply{Body: fatal("FOLDER_FATAL_1", "Folder not found.")})
	if _, err := h.List(context.Background(), "https://webshare.cz/#/folder/abc", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("dead folder: %v", err)
	}
}
