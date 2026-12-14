// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The cockpit's presentation model.
//
// The accepted cockpit draws the network on a world map: zones (places),
// devices inside them, and a per-device "archetype" that decides whether
// the device is drawn as an open frame or under a glass dome.
//
// cmesh does not know where its devices are, and it does not know what runs
// inside them. So the model below is built from what the mesh actually
// knows, and says so where it has nothing:
//
//   - there is ONE zone — the deployment itself. The map places every device
//     in the same spot and the cockpit spreads them into a cluster, which is
//     the honest picture: this is one self-hosted network;
//   - a device's reachability decides its shape: a device that announced an
//     address is drawn open (something can dial it), a device without one is
//     drawn sealed (it can only be reached through another member);
//   - geography is reported as NOT REGISTERED rather than invented — a
//     fabricated city is worse than an empty field;
//   - the container fingerprint is reported as NOT COLLECTED. cmesh does not
//     profile the machine it runs on.

import (
	"fmt"
	"strings"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// CockpitZone is one place in the cockpit's map.
type CockpitZone struct {
	ZoneID        string     `json:"zone_id"`
	ZoneName      string     `json:"zone_name"`
	ZoneCode      string     `json:"zone_code"`
	Environment   string     `json:"environment_type"`
	LocationLabel string     `json:"location_label"`
	GeoLat        float64    `json:"geo_lat"`
	GeoLng        float64    `json:"geo_lng"`
	GeoCoordLabel string     `json:"geo_coord_label"`
	Description   string     `json:"description"`
	Position3D    [3]float64 `json:"position_3d"`
}

// CockpitMember is one device as the cockpit draws it.
type CockpitMember struct {
	DeviceID    string `json:"device_id"`
	DisplayName string `json:"display_name"`
	// RttMicros is the member's own measured anchor round-trip from its
	// signed announce; omitted until its first heartbeat completes. The
	// panel's probe module renders it (labelled as one beat stale) or
	// shows "no measurement" for an absent key.
	RttMicros int64  `json:"rtt_micros,omitempty"`
	Alias     string `json:"alias,omitempty"`
	ZoneID    string `json:"zone_id"`
	ZoneName  string `json:"zone_name"`

	GeoLat        float64 `json:"geo_lat"`
	GeoLng        float64 `json:"geo_lng"`
	GeoCity       string  `json:"geo_city"`
	GeoCoordLabel string  `json:"geo_coord_label"`

	// TeamID/TeamName are the device's verified team (用户组). Empty means
	// 未归属 (unassigned) — the panel shows it in the unassigned bucket,
	// never a default group.
	TeamID   string `json:"team_id,omitempty"`
	TeamName string `json:"team_name,omitempty"`

	Role             string `json:"role"` // anchor | local | member
	IsAnchor         bool   `json:"is_anchor"`
	IsLocal          bool   `json:"is_local"`
	Archetype        string `json:"container_archetype"`
	HasPublicInbound bool   `json:"has_public_inbound"`
	NATTypeLabel     string `json:"nat_type_label"`

	InRoster             bool                    `json:"in_roster"`
	Online               bool                    `json:"online"`
	Endpoints            []string                `json:"endpoints"`
	LastSeen             string                  `json:"last_seen"`
	Transport            string                  `json:"transport"` // direct | relay | pending | unavailable
	PeersConnected       []string                `json:"peers_connected"`
	ActiveCommSummary    string                  `json:"active_comm_summary"`
	DiagnosticReason     string                  `json:"diagnostic_reason"`
	DiagnosticSuggestion string                  `json:"diagnostic_suggestion"`
	ContainerConfig      *CockpitContainerConfig `json:"container_config,omitempty"`
}

// CockpitContainerConfig is the device's runtime fingerprint — the
// member's OWN signed self-report (MemberEnv), passed through. The key is
// omitted for a member that never reported, and the fields that cannot be
// honestly collected from inside a member process no longer exist here:
// the image name is invisible to the container it runs in, and a CPU
// quota we do not read has no row. The booleans are pointers like their
// wire counterparts: false is a REPORTED fact, nil means not reported.
type CockpitContainerConfig struct {
	Runtime     string `json:"runtime,omitempty"`
	Version     string `json:"version,omitempty"`
	Root        *bool  `json:"root,omitempty"`
	CapNetAdmin *bool  `json:"cap_net_admin,omitempty"`
	TUNDevice   *bool  `json:"tun_device,omitempty"`
	OSArch      string `json:"OS_arch,omitempty"`
	// The static hardware spec, passed through from the member's own
	// signed report verbatim: machine hostname, logical core count, total
	// physical memory and the state directory's disk capacity. All four
	// are spec readings taken once at join, and each is absent from the
	// JSON when the member's platform could not read it — the same
	// absence-is-an-omitted-key rule as the rest of the block.
	Hostname       string `json:"hostname,omitempty"`
	CPUCores       int    `json:"cpu_cores,omitempty"`
	MemTotalBytes  uint64 `json:"mem_total_bytes,omitempty"`
	DiskTotalBytes uint64 `json:"disk_total_bytes,omitempty"`
	// MemoryLimit renders the cgroup v2 memory.max in MiB, or "未设限"
	// when the member reported no readable limit.
	MemoryLimit string `json:"memory_limit,omitempty"`
	Workdir     string `json:"workdir,omitempty"`
}

// cockpitEnvFromReport translates the wire env report into the panel's
// environment block. The translation is the only place "not collected"
// may still appear — as 未设限, the honest rendering of a member that
// reports no cgroup memory limit — and never as a stand-in for data.
func cockpitEnvFromReport(env *discovery.MemberEnv) *CockpitContainerConfig {
	memLimit := ""
	if env.MemMaxBytes > 0 {
		memLimit = fmt.Sprintf("%d MiB", env.MemMaxBytes/(1024*1024))
	} else {
		memLimit = "未设限"
	}
	priv := &CockpitContainerConfig{
		Runtime:        env.Runtime,
		Version:        env.Version,
		Root:           env.Root,
		CapNetAdmin:    env.CapNetAdmin,
		TUNDevice:      env.Tun,
		OSArch:         env.OSArch,
		Hostname:       env.Hostname,
		CPUCores:       env.CPUCores,
		MemTotalBytes:  env.MemTotalBytes,
		DiskTotalBytes: env.DiskTotalBytes,
		MemoryLimit:    memLimit,
		Workdir:        env.Workdir,
	}
	return priv
}

// CockpitPayload is the whole cockpit response.
type CockpitPayload struct {
	AccountID       string          `json:"account_id"`
	NetworkName     string          `json:"network_name"`
	RosterVersion   uint64          `json:"roster_version"`
	GeneratedAt     string          `json:"generated_at"`
	DiscoveryStatus string          `json:"discovery_status"`
	IsCached        bool            `json:"is_cached"`
	LastSyncAt      string          `json:"last_sync_at"`
	RetryInSeconds  *int            `json:"retry_in_seconds"`
	Zones           []CockpitZone   `json:"zones"`
	Members         []CockpitMember `json:"members"`
}

// The single zone of a self-hosted deployment.
const (
	cockpitZoneID   = "zone_self_hosted"
	cockpitZoneName = "私有中转网络 · 本部署"
	cockpitZoneCode = "ZONE-01 / SELF-HOSTED"
	// notRegistered is what cmesh says about a device's location, because
	// cmesh does not collect one.
	notRegistered = "未登记"
	// notCollected is what cmesh says about a device's runtime, because
	// cmesh does not profile one.
	notCollected = "未采集"
)

// coordLabel renders a lat/lng pair as a short human-readable label.
func coordLabel(lat, lng float64) string {
	return fmt.Sprintf("%.4f°N, %.4f°E", lat, lng)
}

// buildCockpitPayload turns the live roster into the cockpit's view model.
// networkName is the operator-set label; empty falls back to the account ID
// here too, so both response shapes agree on the same name.
func buildCockpitPayload(rows []PanelMember, accountID identity.DeviceID, rosterVersion uint64, generatedAt time.Time, connected bool, retrySeconds int, networkName string) CockpitPayload {
	now := generatedAt.UTC()
	// The zone aggregates its members' geography: when every member has
	// reported a location, the zone reflects it instead of claiming the
	// network "does not collect location" — that sentence is only true
	// while nobody has opted in.
	zoneLoc, zoneGeo, zoneDesc := "本部署 · 成员地理位置未登记",
		"地理未登记 · cmesh 不采集位置信息",
		"本网络的所有成员都在同一个私有部署中；成员之间的地理位置未被采集。中转服务由具备公网条件的节点按需提供。"
	if len(rows) > 0 {
		reported := 0
		var cities []string
		for _, r := range rows {
			if r.GeoCity != "" || r.GeoRegion != "" {
				reported++
				label := r.GeoCity
				if label == "" {
					label = r.GeoRegion
				}
				cities = append(cities, label)
			}
		}
		if reported == len(rows) && reported > 0 {
			zoneLoc = fmt.Sprintf("本部署 · 成员已上报地理位置 (%s)", strings.Join(cities, "、"))
			zoneGeo = fmt.Sprintf("已采集 · %d/%d 节点上报", reported, len(rows))
			zoneDesc = "本网络的成员已通过签名 announce 上报自身地理位置；位置由节点自行声明。"
		} else if reported > 0 {
			zoneLoc = fmt.Sprintf("本部署 · %d/%d 节点已上报地理位置", reported, len(rows))
			zoneGeo = "部分采集 · 其余节点未登记"
			zoneDesc = "部分成员已上报地理位置；未上报的成员保持未登记。"
		}
	}
	nameLabel := networkName
	if nameLabel == "" {
		nameLabel = string(accountID)
	}
	payload := CockpitPayload{
		AccountID:       string(accountID),
		NetworkName:     nameLabel,
		RosterVersion:   rosterVersion,
		GeneratedAt:     now.Format(time.RFC3339),
		DiscoveryStatus: "connected",
		IsCached:        false,
		LastSyncAt:      now.Format(time.RFC3339),
		RetryInSeconds:  nil,
		Zones: []CockpitZone{{
			ZoneID:        cockpitZoneID,
			ZoneName:      cockpitZoneName,
			ZoneCode:      cockpitZoneCode,
			Environment:   "私有部署 (Self-Hosted Deployment)",
			LocationLabel: zoneLoc,
			GeoCoordLabel: zoneGeo,
			Description:   zoneDesc,
			Position3D:    [3]float64{0, 0, 0},
		}},
		Members: make([]CockpitMember, 0, len(rows)),
	}
	if !connected {
		payload.DiscoveryStatus = "disconnected_cached"
		payload.IsCached = true
		payload.RetryInSeconds = &retrySeconds
	}
	for _, row := range rows {
		m := CockpitMember{
			DeviceID:    row.DeviceID.String(),
			DisplayName: row.Name,
			RttMicros:   row.RttMicros,
			ZoneID:      cockpitZoneID,
			ZoneName:    cockpitZoneName,
			TeamID:      row.TeamID,
			TeamName:    row.TeamName,
			// Geography: what the device's signed announce reported. A
			// device that never reported one stays 未登记 — the honest
			// answer — and its coordinates stay (0,0) so the map does not
			// pin it to a place nobody claimed.
			Role:           "member",
			IsAnchor:       row.IsAnchor,
			IsLocal:        row.IsLocal,
			InRoster:       true,
			Online:         row.Online,
			Endpoints:      row.Endpoints,
			LastSeen:       row.LastSeen,
			PeersConnected: []string{},
		}
		// The environment block appears ONLY when the member announced
		// one. It used to render twelve rows of 未采集 for facts cmesh
		// never measured — noise that drowned the honest answer. The
		// fields that cannot be honestly collected from inside a member
		// process were deleted outright (the image name is invisible to
		// the container it runs in; CPU quota we do not read), and the
		// rest carry the member's own signed self-report.
		if row.Env != nil {
			m.ContainerConfig = cockpitEnvFromReport(row.Env)
		}
		// The device's own location claim, verbatim. When it reported none the
		// model keeps 未登记, exactly as before geo collection existed — the
		// backward-compatible shape.
		if row.GeoCity != "" || row.GeoRegion != "" || row.GeoLat != 0 || row.GeoLng != 0 {
			m.GeoLat = row.GeoLat
			m.GeoLng = row.GeoLng
			if row.GeoCity != "" {
				m.GeoCity = row.GeoCity
			} else {
				m.GeoCity = row.GeoRegion
			}
			if row.GeoRegion != "" {
				m.GeoCoordLabel = fmt.Sprintf("%s · %s", row.GeoRegion, coordLabel(row.GeoLat, row.GeoLng))
			} else {
				m.GeoCoordLabel = coordLabel(row.GeoLat, row.GeoLng)
			}
		} else {
			m.GeoCity = notRegistered
			m.GeoCoordLabel = "地理未登记 · 节点未上报位置"
		}
		if m.Endpoints == nil {
			m.Endpoints = []string{}
		}
		switch {
		case row.IsAnchor:
			m.Role = "anchor"
			m.Archetype = "public_anchor_tower"
			m.HasPublicInbound = true
			m.NATTypeLabel = "公网可达锚点 · 发现节点"
			m.ActiveCommSummary = "名册分发与端点协调"
		case len(row.Endpoints) > 0:
			m.Role = "member"
			if row.IsLocal {
				m.Role = "local"
			}
			m.Archetype = "nat_traversal_workstation"
			m.HasPublicInbound = false
			m.NATTypeLabel = "已公告直连端点 · 可被点对点直连"
			m.ActiveCommSummary = "直连可达"
		case row.Online:
			m.Archetype = "nat_restricted_sandbox"
			m.NATTypeLabel = "仅出站受限 · 无直连端点，经锚点中转"
			m.ActiveCommSummary = "经锚点中转可达"
		default:
			m.Archetype = "cgnat_archive_vault"
			m.NATTypeLabel = "当前离线 · 仍保留名册席位"
			m.ActiveCommSummary = "离线（仍在名册）"
		}
		switch {
		case !row.Online:
			m.Transport = "unavailable"
			m.DiagnosticReason = fmt.Sprintf("设备当前离线，最后在线 %s", row.LastSeenRel)
			m.DiagnosticSuggestion = "检查该设备是否仍在运行并已公告端点；离线设备保留名册席位，不会被除名。"
		case len(row.Endpoints) == 0:
			m.Transport = "relay"
			m.DiagnosticReason = "该设备没有公告任何直连端点，其他成员无法直接拨它。"
			m.DiagnosticSuggestion = "在该设备上以 --listen 启动以公告直连端点；否则流量需经锚点中转。"
		default:
			m.Transport = "direct"
			m.DiagnosticReason = fmt.Sprintf("该设备已公告 %d 个直连端点。", len(row.Endpoints))
			m.DiagnosticSuggestion = "可直接点对点直连；无需中转。"
		}
		payload.Members = append(payload.Members, m)
	}
	return payload
}
