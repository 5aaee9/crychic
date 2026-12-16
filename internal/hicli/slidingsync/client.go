package slidingsync

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"

	"maunium.net/go/mautrix"

	"crychic/internal/msc"
)

// MUnknownPos means the server expired the connection; restart it without a pos.
var MUnknownPos = mautrix.RespError{ErrCode: "M_UNKNOWN_POS", StatusCode: http.StatusBadRequest}

func IsUnknownPos(err error) bool {
	return errors.Is(err, MUnknownPos)
}

// Conn sends sync requests to the unstable endpoint. No spec release contains
// MSC4186 yet, so there is no stable endpoint to prefer.
type Conn struct {
	Client *mautrix.Client
	// LazyWildcardState stands in for "all state with lazy members" on the
	// unstable endpoint, which drops lazy loading whenever all state is requested.
	LazyWildcardState []StateMatcher
}

func (c *Conn) Sync(ctx context.Context, req *Request) (*Response, error) {
	body, err := toUnstableRequest(req, c.LazyWildcardState)
	if err != nil {
		return nil, err
	}
	query := make(map[string]string)
	if req.Pos != "" {
		query["pos"] = req.Pos
	}
	if req.Timeout > 0 {
		query["timeout"] = strconv.Itoa(req.Timeout)
	}
	if req.SetPresence != "" {
		query["set_presence"] = string(req.SetPresence)
	}
	path := mautrix.ClientURLPath{"unstable", msc.SlidingSyncEndpoint.Unstable, "sync"}
	data, err := c.Client.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:      http.MethodPost,
		URL:         c.Client.BuildURLWithQuery(path, query),
		RequestJSON: body,
	})
	if err != nil {
		return nil, err
	}
	var resp Response
	if err = json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	if err = normalizeUnstableResponse(data, &resp, c.Client.UserID); err != nil {
		return nil, err
	}
	return &resp, nil
}
