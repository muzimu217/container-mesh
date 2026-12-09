package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// displayNameStack is panelStack with the handles this guard needs: the
// server itself (for SetNetworkName) and the live discovery node (for
// applying announces that carry names).
func displayNameStack(t *testing.T) (*httptest.Server, *Server, *identity.MemberList, []*identity.Device, *discovery.Node) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	var devs []*identity.Device
	for i := 0; i < 2; i++ {
		dev, err := identity.Generate()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := acc.IssueCert(dev, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := members.Add(*cert); err != nil {
			t.Fatal(err)
		}
		devs = append(devs, dev)
	}
	srv := New(Config{PanelToken: "name-token", AnchorDeviceID: devs[0].ID()})
	srv.SetWebRoot(fixtureWebRoot(t, fixtureWebLayer()))
	node := srv.EnableDiscovery(members)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.StopDiscovery)
	return ts, srv, members, devs, node
}

// panelNames reads /api/mesh and returns (network_name, name-of-id).
func panelNames(t *testing.T, url string, id identity.DeviceID) (string, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url+"/api/mesh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Panel-Token", "name-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/mesh returned %d, want 200", resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		NetworkName string `json:"network_name"`
		Members     []struct {
			DeviceID    string `json:"device_id"`
			DisplayName string `json:"display_name"`
		} `json:"members"`
	}
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("/api/mesh body did not decode: %v (%s)", err, b)
	}
	var name string
	for _, m := range payload.Members {
		if m.DeviceID == id.String() {
			name = m.DisplayName
		}
	}
	return payload.NetworkName, name
}

// TestThePanelShowsTheOperatorNetworkNameAndSelfReportedMemberNames pins
// the two naming surfaces the owner asked for: the top bar carries the
// operator-set network label, and a member who announced a display name
// wears it — while an unnamed member keeps its device ID, never a blank
// label.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/relay/panel.go,
// revert the nameLabel block to the bare `NetworkName:
// string(members.AccountID)` — the middle assertion goes red
// ("network_name stayed the account ID"). Restore the row.Name fallback
// (`row.Name = id.String()` deleted, DisplayName assigned unconditionally)
// and the last assertion goes red ("the unnamed member showed a blank
// name").
func TestThePanelShowsTheOperatorNetworkNameAndSelfReportedMemberNames(t *testing.T) {
	ts, srv, members, devs, node := displayNameStack(t)

	// Phase one — nobody has announced anything and no name was set: the
	// panel is exactly what it always was. Account ID up top, device IDs
	// on every row.
	got, named := panelNames(t, ts.URL, devs[0].ID())
	if got != members.AccountID.String() {
		t.Fatalf("with no operator name the panel showed network_name %q, want the account ID", got)
	}
	if named != devs[0].ID().String() {
		t.Fatalf("an unannounced member showed %q, want the device ID fallback", named)
	}

	// Phase two — one named and one unnamed announce, plus the operator's
	// network label: the named member wears its label, the unnamed one
	// keeps the device ID, the top bar carries the label.
	now := time.Now().UTC()
	node.Register(discovery.MemberAnnounce{
		DeviceID:    devs[0].ID(),
		Endpoints:   []string{"198.51.100.9:7000"},
		DisplayName: "组织锚点",
		Timestamp:   now,
	}, now)
	node.Register(discovery.MemberAnnounce{
		DeviceID:  devs[1].ID(),
		Endpoints: []string{"198.51.100.10:7000"},
		Timestamp: now,
	}, now)
	srv.SetNetworkName("工作室主网")

	got, named = panelNames(t, ts.URL, devs[0].ID())
	if got != "工作室主网" {
		t.Fatalf("network_name stayed %q after SetNetworkName, want 工作室主网", got)
	}
	if named != "组织锚点" {
		t.Fatalf("the named member showed %q, want its announced label 组织锚点", named)
	}
	_, unnamed := panelNames(t, ts.URL, devs[1].ID())
	if unnamed != devs[1].ID().String() {
		t.Fatalf("the unnamed member showed %q, want the device ID fallback", unnamed)
	}
}
