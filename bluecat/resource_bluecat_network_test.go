package bluecat

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"terraform-provider-bluecat/bluecat/utils"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// newNetworkReadTest returns a network already in state and a connector to a
// fake Gateway that answers every network GET with the given status and body.
func newNetworkReadTest(t *testing.T, status int, body string) (*schema.ResourceData, *utils.Connector) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{"access_token": "test"}`))
	}))
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("unexpected URL error: %s", err)
	}
	connector, err := utils.NewConnector(utils.HostConfig{
		Host:      serverURL.Hostname(),
		Port:      serverURL.Port(),
		Transport: serverURL.Scheme,
		Version:   "1",
	}, &utils.APIRequestBuilder{}, &utils.APIHttpRequester{})
	if err != nil {
		t.Fatalf("unexpected connector error: %s", err)
	}

	data := schema.TestResourceDataRaw(t, ResourceNetwork().Schema, map[string]interface{}{
		"configuration": "test",
		"cidr":          "10.0.0.0/24",
	})
	data.SetId("10.0.0.0/24")
	return data, connector
}

func TestGetNetworkRemovesMissingNetworkFromState(t *testing.T) {
	// A network deleted outside Terraform must leave state so the plan recreates it.
	data, connector := newNetworkReadTest(t, http.StatusNotFound,
		`{"message": "No IP4Network found with address 10.0.0.0/24"}`)

	if err := getNetwork(data, connector); err != nil {
		t.Fatalf("unexpected read error: %s", err)
	}
	if got := data.Id(); got != "" {
		t.Fatalf("expected the ID to be cleared, got %s", got)
	}
}

func TestGetNetworkKeepsStateOnOtherErrors(t *testing.T) {
	// Any other failure must be reported, without dropping the network from state.
	data, connector := newNetworkReadTest(t, http.StatusInternalServerError,
		`{"message": "Internal Server Error"}`)

	err := getNetwork(data, connector)
	if err == nil {
		t.Fatal("expected a read error")
	}
	if !strings.Contains(err.Error(), "Getting Network 10.0.0.0/24 failed") {
		t.Fatalf("unexpected read error: %s", err)
	}
	if got := data.Id(); got != "10.0.0.0/24" {
		t.Fatalf("expected the ID to be kept, got %s", got)
	}
}
