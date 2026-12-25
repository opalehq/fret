package nzbget

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/clients"
)

type fields = map[string]any

// fake answers as NZBGet does.
type fake struct {
	*httptest.Server
	t       *testing.T
	status  int // to answer whatever is asked, 0 for the normal answer
	version string
	keep    string
	queue   []fields
	history []fields
	files   []fields
	lost    bool // the .nzb of failed jobs is gone
	calls   []string
	params  map[string][]any // last ones of each method, and of each command of editqueue
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, version: "26.3", keep: "30", params: map[string][]any{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	user, pass, _ := r.BasicAuth()
	if r.URL.Path != "/jsonrpc" {
		http.NotFound(w, r)
		return
	}
	if pass != "right" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	var in struct {
		Method string
		Params []any
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		f.t.Error(err)
	}
	if user == "adder" && in.Method != "version" {
		_, _ = w.Write([]byte(`{"version":"1.1","error":{"name":"JSONRPCError","code":401,"message":"Access denied"}}`))
		return
	}
	f.calls, f.params[in.Method] = append(f.calls, in.Method), in.Params
	var out any
	switch in.Method {
	case "version":
		out = f.version
	case "config":
		out = []fields{{"Name": "KeepHistory", "Value": f.keep}}
	case "status":
		out = fields{"DownloadRateLo": 5000, "DownloadRateHi": 0}
	case "listgroups":
		out = f.queue
	case "history":
		out = f.history
	case "listfiles":
		out = f.files
	case "append":
		f.queue = append(f.queue, fields{"NZBID": 7, "NZBName": strings.TrimSuffix(in.Params[0].(string), ".nzb"), "Status": "QUEUED", "Parameters": in.Params[9]})
		out = 7
	case "editqueue":
		command := in.Params[0].(string)
		if command == "GroupDelete" && len(f.queue) == 1 && f.queue[0]["Status"] == "REPAIRING" {
			f.queue, f.history = nil, []fields{{"NZBID": 8, "Status": "FAILURE/PAR"}}
		}
		f.params[command] = in.Params[1:]
		if command == "HistoryRedownload" && !f.lost {
			f.queue, f.history = append(f.queue, fields{"NZBID": f.history[0]["NZBID"], "Status": "QUEUED"}), f.history[1:]
		}
		out = true
	}
	_ = json.NewEncoder(w).Encode(fields{"version": "1.1", "result": out})
}

func (f *fake) open() *client {
	return New("Fret").Open(clients.Conn{URL: f.URL, Login: "admin", Secret: "right"}).(*client)
}

func TestVersionAndRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	if v, err := c.Version(ctx); err != nil || v != "26.3" {
		t.Fatal(v, err)
	}
	f.keep = "0"
	if _, err := c.Version(ctx); !errors.Is(err, clients.ErrUnsupported) || !strings.Contains(err.Error(), "KeepHistory") {
		t.Error(err)
	}
	f.keep = "1"
	for version, ok := range map[string]bool{"24.3": true, "24.2": false, "25.0": true, "27.0-testing-20261225": true, "23.0": false, "21.1": false, "hello": false} {
		f.version = version
		if _, err := c.Version(ctx); ok != (err == nil) || !ok && !errors.Is(err, clients.ErrUnsupported) {
			t.Errorf("%s: %v", version, err)
		}
	}
	for status, want := range map[int]error{403: clients.ErrAuth, 404: clients.ErrUnsupported, 302: clients.ErrUnsupported, 502: clients.ErrUnreachable} {
		f.status = status
		if _, err := c.Version(ctx); !errors.Is(err, want) {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
	f.status, f.version = 0, "26.3"
	c.conn.Login = "adder"
	if _, err := c.Version(ctx); !errors.Is(err, clients.ErrAuth) || !strings.Contains(err.Error(), "ControlUsername") {
		t.Error(err)
	}
	c.conn.Secret = "wrong"
	if _, err := c.Version(ctx); !errors.Is(err, clients.ErrAuth) {
		t.Error(err)
	}
	if got := New("x").Open(clients.Conn{URL: "http://nas/nzbget/jsonrpc"}).(*client).url; got != "http://nas/nzbget/jsonrpc" {
		t.Error(got)
	}
	f.Close()
	if _, err := c.List(ctx); !errors.Is(err, clients.ErrUnreachable) || strings.Contains(err.Error(), "http://") {
		t.Error(err)
	}
}

func TestStates(t *testing.T) {
	for status, want := range map[string]clients.State{
		"QUEUED": clients.StateQueued, "PAUSED": clients.StatePaused, "DOWNLOADING": clients.StateDownloading,
		"PP_QUEUED": clients.StateProcessing, "REPAIRING": clients.StateProcessing, "QS_EXECUTING": clients.StateProcessing,
	} {
		j := job{Status: status, SizeHi: 1, SizeLo: 10, LeftLo: 4}
		if d := j.download(); d.State != want || d.Complete || d.Size != 1<<32+10 || d.Received != 1<<32+6 {
			t.Errorf("%s: %+v", status, d)
		}
	}
	for status, ok := range map[string]bool{
		"SUCCESS/ALL": true, "SUCCESS/HEALTH": true, "WARNING/SCRIPT": true,
		"WARNING/HEALTH": false, "WARNING/PASSWORD": false, "FAILURE/PAR": false, "DELETED/COPY": false, "FAILURE/NEW": false,
	} {
		j := job{Status: status, DestDir: "/a", over: true}
		d := j.download()
		if d.Complete != ok || (d.State == clients.StateDone) != ok || (d.Error == "") != ok || (d.Path == "/a") != ok {
			t.Errorf("%s: %+v", status, d)
		}
	}
	j := job{Status: "FETCHING", Kind: "URL"}
	if d := j.download(); d.State != clients.StateMetadata || d.Size != -1 {
		t.Errorf("%+v", d)
	}
}

func TestList(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	f.queue = []fields{{"NZBID": 1, "NZBName": "a", "Status": "DOWNLOADING"}, {"NZBID": 2, "NZBName": "b", "Status": "DOWNLOADING"}}
	f.history = []fields{{"NZBID": 3, "NZBName": "c", "Status": "SUCCESS/ALL"}, {"NZBID": 4, "NZBName": "d", "Status": "DELETED/MANUAL"}}
	list, err := c.List(ctx)
	if err != nil || len(list) != 3 || list[0].ID != "3" || list[1].Speed != 5000 || list[2].Speed != 0 {
		t.Fatalf("%+v, %v", list, err)
	}
	read := func() bool {
		t.Helper()
		f.calls = nil
		if list, err = c.List(ctx); err != nil {
			t.Fatal(err)
		}
		return slices.Contains(f.calls, "history")
	}
	if read() {
		t.Error("the history was read again for nothing")
	}
	f.queue, f.history = f.queue[1:], append(f.history, fields{"NZBID": 1, "NZBName": "a", "Status": "SUCCESS/ALL"})
	if !read() || len(list) != 3 {
		t.Error("a job that left the queue is not looked for in the history")
	}
	f.queue, f.history = append(f.queue, fields{"NZBID": 3, "NZBName": "c", "Status": "QUEUED"}), f.history[1:]
	if !read() || len(list) != 3 {
		t.Errorf("a job back in the queue is still in the history: %+v", list)
	}
	if err := c.Pause(ctx, "2"); err != nil {
		t.Fatal(err)
	}
	if !read() {
		t.Error("a change by Fret does not make it read the history again")
	}
}

func TestAdd(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	it := clients.Item{Key: "FR-0042", FileName: `a/b "c" {{x}}.NZB`, File: []byte("<nzb/>"), Password: "é<&'"}
	add := func() {
		t.Helper()
		if id, err := c.Add(ctx, it); err != nil || id != "7" {
			t.Fatal(id, err)
		}
	}
	add()
	p := f.params["append"]
	if p[0] != "a b 'c' {x}.nzb" || p[1] != base64.StdEncoding.EncodeToString(it.File) || p[5] != false || p[8] != "FORCE" {
		t.Errorf("%v", p)
	}
	param := func(name string) string {
		for _, x := range f.params["append"][9].([]any) {
			if x.(fields)["Name"] == name {
				return x.(fields)["Value"].(string)
			}
		}
		return ""
	}
	if param(paramKey) != "FR-0042" || param(password) != it.Password || param(paramName) != "" {
		t.Errorf("%v", p[9])
	}
	f.calls = nil
	add()
	if slices.Contains(f.calls, "append") {
		t.Error("given twice")
	}

	// Another parcel of the same name gets a folder of its own.
	it.Key = "FR-0043"
	add()
	if got := f.params["append"][0]; got != "a b 'c' {x} (2).nzb" || param(paramName) != "a b 'c' {x}" {
		t.Error(got, param(paramName))
	}

	// A failed one is given again.
	f.queue, f.history = nil, []fields{{"NZBID": 5, "NZBName": "z", "Status": "FAILURE/PAR", "Parameters": []fields{{"Name": paramKey, "Value": "FR-0044"}}}}
	it.Key, it.Password = "FR-0044", `a"b\c`
	add()
	if p := f.params["append"]; p[5] != true || param(password) != "" {
		t.Error("NZBGet would keep the escapes of this password", p)
	}
	if got := f.params["GroupSetParameter"][0]; got != password+`=a"b\c` || f.params["GroupResume"] == nil {
		t.Error(got)
	}

	if _, err := c.Add(ctx, clients.Item{Link: "magnet:?"}); !errors.Is(err, clients.ErrRejected) {
		t.Error(err)
	}
}

func TestActions(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	f.queue = []fields{{"NZBID": 1, "Status": "QUEUED"}, {"NZBID": 2, "Status": "UNPACKING"}}
	f.history = []fields{{"NZBID": 3, "Status": "FAILURE/HEALTH"}, {"NZBID": 4, "Status": "SUCCESS/ALL"}}
	if err := c.Pause(ctx, "1"); err != nil || f.params["GroupPause"][1].([]any)[0] != 1.0 {
		t.Error(err, f.params["GroupPause"])
	}
	if err := c.Pause(ctx, "2"); !errors.Is(err, clients.ErrRejected) {
		t.Error(err)
	}
	if err := c.Pause(ctx, "4"); err != nil {
		t.Error(err)
	}
	if id, err := c.Resume(ctx, "1"); err != nil || id != "1" || f.params["GroupResume"] == nil {
		t.Error(id, err)
	}
	f.lost = true
	if _, err := c.Resume(ctx, "3"); !errors.Is(err, clients.ErrNoDownload) {
		t.Error("the .nzb is gone, it has to be given again:", err)
	}
	f.lost = false
	if id, err := c.Resume(ctx, "3"); err != nil || id != "3" {
		t.Error(id, err)
	}
	if err := c.Remove(ctx, "1", false); err != nil || f.params["GroupDelete"] == nil {
		t.Error(err)
	}
	if err := c.Remove(ctx, "4", false); err != nil || f.params["HistoryFinalDelete"] == nil {
		t.Error(err)
	}
	f.calls = nil
	_, resumed := c.Resume(ctx, "9")
	for _, err := range []error{c.Pause(ctx, "9"), resumed, c.Remove(ctx, "9", true)} {
		if !errors.Is(err, clients.ErrNoDownload) {
			t.Error(err)
		}
	}
	if slices.Contains(f.calls, "editqueue") {
		t.Error("something was asked about a job NZBGet does not have")
	}
}

func TestContent(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	f.history = []fields{
		{"NZBID": 1, "NZBName": "a", "Status": "SUCCESS/ALL", "DestDir": "/dl/a"},
		{"NZBID": 2, "NZBName": "b", "Status": "SUCCESS/ALL", "DestDir": "/dl/b"},
		{"NZBID": 3, "NZBName": "b", "Status": "SUCCESS/ALL", "DestDir": "/dl/b"},
		{"NZBID": 4, "NZBName": "d", "Status": "SUCCESS/ALL", "DestDir": "/dl/d", "FinalDir": "/films"},
		{"NZBID": 5, "NZBName": "e", "Status": "FAILURE/PAR", "DestDir": "/dl/e"},
	}
	for id, want := range map[string]clients.Content{
		"1": {Dir: "/dl/a", Name: "a", Whole: true, Own: true},
		"2": {Dir: "/dl/b", Name: "b", Whole: true},
		"4": {Dir: "/films", Name: "d", Whole: true},
	} {
		if got, err := c.Content(ctx, id); err != nil || got.Dir != want.Dir || got.Name != want.Name || !got.Whole || got.Own != want.Own {
			t.Errorf("%s: %+v, %v", id, got, err)
		}
	}
	if _, err := c.Content(ctx, "5"); !errors.Is(err, clients.ErrRejected) {
		t.Error(err)
	}
}

func TestFiles(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	f.files = []fields{
		{"ID": 11, "Filename": "a.rar", "FileSizeLo": 100, "RemainingSizeLo": 25},
		{"ID": 12, "Filename": "a.par2", "FileSizeLo": 10, "RemainingSizeLo": 10},
		{"ID": 13, "Filename": "a.vol00+01.PAR2", "FileSizeLo": 10, "RemainingSizeLo": 10},
	}
	files, err := c.Files(ctx, "1")
	if err != nil || len(files) != 2 || files[0].Index != 11 || files[0].Progress != 0.75 {
		t.Fatalf("%+v, %v", files, err)
	}
	if err := c.SetFiles(ctx, "1", []int{11, 99}, clients.FileSkip); err != nil {
		t.Error(err)
	}
	if ids := f.params["FileDelete"][1].([]any); len(ids) != 1 || ids[0] != 11.0 {
		t.Error(ids)
	}
	if err := c.SetFiles(ctx, "1", []int{12}, clients.FileHigh); err != nil || f.params["FileMoveTop"] == nil {
		t.Error(err)
	}
	if err := c.SetFiles(ctx, "1", []int{99}, clients.FileSkip); !errors.Is(err, clients.ErrNoDownload) {
		t.Error(err)
	}
	if _, err := c.Files(ctx, "0"); !errors.Is(err, clients.ErrNoDownload) {
		t.Error("zero is every job to NZBGet", err)
	}
	f.files = nil
	if _, err := c.Files(ctx, "1"); !errors.Is(err, clients.ErrNoDownload) {
		t.Error(err)
	}
}

func TestRemoveWhileRepairing(t *testing.T) {
	ctx := context.Background()
	stopping = 0
	f := newFake(t)
	c := f.open()
	f.queue = []fields{{"NZBID": 8, "Status": "REPAIRING"}}
	if err := c.Remove(ctx, "8", true); err != nil || f.params["HistoryFinalDelete"] == nil {
		t.Error("its files stay with NZBGet:", err)
	}
	f.queue, f.history = []fields{{"NZBID": 9, "Status": "UNPACKING"}}, nil
	if err := c.Remove(ctx, "9", true); !errors.Is(err, clients.ErrRejected) {
		t.Error("never stopped:", err)
	}
}
