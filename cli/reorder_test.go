package cli

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hvish/taskroll/internal/web"
)

// Sorting on the board and by a command with an access token: by the ids of
// neighbours, held to the page's token, and in the log.
func TestReorderOnAServer(t *testing.T) {
	data := t.TempDir()
	at, browser, csrf, token, _ := deniedServer(t, data)
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	order := func() string {
		t.Helper()
		_, body := call(t, browser, http.MethodGet, at+"/api/items?project=SHOP&all=1", "", nil)
		var rows []web.Row
		if err := json.Unmarshal([]byte(body), &rows); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return strings.Join(ids, " ")
	}
	post := func(id, body string, header map[string]string, want int, says string) {
		t.Helper()
		if status, got := call(t, browser, http.MethodPost, at+"/api/items/"+id+"/reorder", body, header); status != want || !strings.Contains(got, says) {
			t.Errorf("%s %s: %d %s", id, body, status, got)
		}
	}
	command := func(want int, says string, args ...string) {
		t.Helper()
		body, _ := json.Marshal(web.CommandRequest{Args: args, Project: "SHOP"})
		if status, got := call(t, http.DefaultClient, http.MethodPost, at+web.CommandPath, string(body), map[string]string{"Authorization": "Bearer " + token}); status != want || !strings.Contains(got, says) {
			t.Errorf("%v: %d %s", args, status, got)
		}
	}
	if have := order(); have != "SHOP-2 SHOP-3" {
		t.Fatal(have)
	}
	for _, h := range []map[string]string{{"Origin": at}, {"Origin": "https://evil.example", "X-Taskroll-Token": csrf}} {
		post("SHOP-3", `{"first":true}`, h, http.StatusForbidden, "")
	}
	if have := order(); have != "SHOP-2 SHOP-3" {
		t.Errorf("another page sorted: %s", have)
	}
	post("shop-3", `{"before":"SHOP-2"}`, write, 200, `"id":"SHOP-3"`)
	if have := order(); have != "SHOP-3 SHOP-2" {
		t.Error(have)
	}
	post("SHOP-3", `{"after":"SHOP-2","before":"SHOP-1"}`, write, 422, "SHOP-1 is not one of them")
	post("SHOP-3", `{}`, write, 422, "name the place")
	post("SHOP-3", `{"rank":"5"}`, write, 400, "")
	command(200, "SHOP-3 is after SHOP-2", "reorder", "SHOP-3", "--after", "SHOP-2")
	if have := order(); have != "SHOP-2 SHOP-3" {
		t.Error(have)
	}
	command(200, "SHOP-3 is first", "reorder", "SHOP-3", "--first")
	command(200, "SHOP-3 is last", "reorder", "SHOP-3", "--last")
	command(422, "name the place", "reorder", "SHOP-3")
	command(422, "beside itself", "reorder", "SHOP-3", "--before", "SHOP-3")

	var log []string
	for _, e := range readLog(t, data) {
		if e.Args[0] == "reorder" && e.Error == "" {
			log = append(log, e.Via+" "+e.Project+": "+strings.Join(e.Args, " "))
		}
	}
	if want := []string{"board SHOP: reorder shop-3 --before=SHOP-2", "command SHOP: reorder SHOP-3 --after SHOP-2", "command SHOP: reorder SHOP-3 --first", "command SHOP: reorder SHOP-3 --last"}; !slices.Equal(log, want) {
		t.Errorf("the log says %q", log)
	}
}
