package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// S.O.K Server sorts a finished download on POST /api/sort-now, opened by a sort key (S.O.K 1.8 and
// later). It looks for the name in its source folders, at any depth.
// See server/api/sort_now.py in https://github.com/opalehq/S.O.K.

const sokTestName = "fret-connection-test"

// Answers of S.O.K the interface words itself.
var (
	errWrongKey   = errors.New("wrong_key")
	errSortingOff = errors.New("auto_sort_off")
)

// sokBody is a message as it waits in the database. Each name is its own request.
type sokBody struct {
	Names []string `json:"names"`
}

// sendSOK names what was delivered, one request each. A message sent again names everything again:
// S.O.K ignores what it has already sorted.
func (s *Service) sendSOK(ctx context.Context, c hook, body []byte) error {
	var b sokBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, name := range b.Names {
		one, err := json.Marshal(map[string]string{"name": name})
		if err != nil {
			return err
		}
		status, answer, err := s.post(ctx, c.URL+"/api/sort-now", c.Token, one)
		if err != nil {
			return err
		}
		var said struct {
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(answer, &said) // a list on some errors, a page if it is not S.O.K
		switch {
		case status >= 200 && status <= 299:
		case status == http.StatusNotFound && said.Detail == "not_found":
			// Sorted meanwhile by the checks of S.O.K, or a folder it does not watch.
			if name != sokTestName {
				s.log.Info("S.O.K Server does not see a delivered file", "name", name)
			}
		case status == http.StatusUnauthorized && said.Detail == errWrongKey.Error():
			return errWrongKey
		case status == http.StatusConflict && said.Detail == errSortingOff.Error():
			return errSortingOff
		default:
			return fmt.Errorf("HTTP %d", status)
		}
	}
	return nil
}
