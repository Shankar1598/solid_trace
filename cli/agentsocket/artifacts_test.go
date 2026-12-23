package agentsocket_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
)

func TestTheArtifactsClientReachesTheRoutesOfTheSocketWithNoTimeLimit(t *testing.T) {
	var got []string
	mux := http.NewServeMux()
	for route, wildcard := range map[string]string{agentsocket.AddArtifactRoute: "session",
		agentsocket.ChangeArtifactRoute: "id", agentsocket.DeleteArtifactRoute: "id"} {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			got = append(got, r.Method+" "+r.PathValue(wildcard))
			json.NewEncoder(w).Encode(agentapi.Artifact{ID: "a-1"})
		})
	}
	client := agentsocket.Artifacts(serveOnSocket(t, mux.ServeHTTP))
	ctx, caption := context.Background(), "The cart"

	_, addErr := client.AddArtifact(ctx, "s-1", caption, []byte("# Cart"))
	_, changeErr := client.ChangeArtifact(ctx, "a-1", &caption, nil)
	_, deleteErr := client.DeleteArtifact(ctx, "a-1")

	if addErr != nil || changeErr != nil || deleteErr != nil {
		t.Errorf("the calls give %v, %v and %v, want no error", addErr, changeErr, deleteErr)
	}
	if want := []string{"POST s-1", "PATCH a-1", "DELETE a-1"}; !slices.Equal(got, want) {
		t.Errorf("the routes got %q, want %q", got, want)
	}
	if client.HTTP.Timeout != 0 {
		t.Errorf("a call has the time limit %s, want none", client.HTTP.Timeout)
	}
}
