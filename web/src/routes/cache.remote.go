package value

import (
	"context"
	"encoding/json"
	"sync"

	"example.com/token-cache/internal/cache"
	"example.com/token-cache/internal/skgo/params"
	"github.com/tylergannon/skgo"
)

var localStore = sync.OnceValue(func() *cache.Store {
	return cache.New(cache.DefaultRoot())
})

type reply struct {
	cache.Snapshot
	Problem string `json:"problem"`
}

func run(request cache.Request) (string, error) {
	snapshot, err := localStore().Apply(request)
	result := reply{Snapshot: snapshot}
	if err != nil {
		result.Problem = err.Error()
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func inspectCache(_ context.Context, id string) (string, error) {
	return run(cache.Request{Action: "list", ID: id})
}

func changeCache(_ context.Context, _ params.RequestEvent, input string) (string, error) {
	var request cache.Request
	if err := json.Unmarshal([]byte(input), &request); err != nil {
		return "", err
	}
	return run(request)
}

var _ = skgo.Query(inspectCache)
var _ = skgo.Command(changeCache)
