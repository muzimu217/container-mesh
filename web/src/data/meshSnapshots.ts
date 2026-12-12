export type TransportMode = 'direct' | 'relay' | 'pending' | 'unavailable';

export type ScenarioKey =
  | 'normal'
  | 'partial_offline'
  | 'no_endpoint'
  | 'discovery_lost'
  | 'all_online';

// The member's OWN runtime-environment self-report, exactly as its signed
// announce carried it. Absent (undefined) for a member that never
// reported — the UI hides the whole environment block instead of filling
// rows with 未采集. The fields the member cannot honestly collect (image
// name, CPU quota) were deleted from the schema on the owner's
// 2026-12-09 order: they have no row at all.
export interface ContainerInternalConfig {
  runtime?: string;
  version?: string;
  root?: boolean;
  cap_net_admin?: boolean;
  tun_device?: boolean;
  OS_arch?: string;
  // Static hardware spec from the member's signed self-report, read once
  // at join. Each field is absent (undefined) when the member's platform
  // could not read it — the row is hidden, never shown as a fake zero.
  hostname?: string;
  cpu_cores?: number;
  mem_total_bytes?: number;
  disk_total_bytes?: number;
  memory_limit?: string;
  workdir?: string;
}

export type ContainerArchetype =
  | 'public_anchor_tower' // 公网自托管锚点塔（无封闭玻璃罩，开放式多环发射阵列）
  | 'nat_traversal_workstation' // 锥形穿透本地终端（半开放光学导流罩 + 双频打洞探针）
  | 'public_direct_compute' // 开放式直连算力刀片组（有公网/端口映射，无玻璃罩，裸露金属散热矩阵）
  | 'nat_restricted_sandbox' // 严苛 NAT 仅出站受限沙箱（双层密封全包覆防爆玻璃舱，无入站天线）
  | 'cgnat_archive_vault'; // 家庭 CGNAT 归档存储阵列（封闭式重型玻璃护罩 + 双盘位圆柱阵列）

export interface MeshMember {
  device_id: string;
  display_name: string;
  alias?: string;
  // The member's own measured anchor round-trip (microseconds, from its
  // signed announce — one heartbeat stale). Absent until its first
  // heartbeat completes; the probe module renders it or "no measurement".
  rtt_micros?: number;
  zone_id: string;
  zone_name: string;
  geo_lat: number;
  geo_lng: number;
  geo_city: string;
  geo_coord_label: string;
  role: 'anchor' | 'local' | 'member';
  is_anchor: boolean;
  is_local?: boolean;
  container_archetype: ContainerArchetype;
  has_public_inbound: boolean; // True = Open unshielded architecture (no glass dome); False = NAT/Restricted glass enclosure
  nat_type_label: string;
  in_roster: boolean; // 1. Membership
  online: boolean; // 2. Liveness
  endpoints: string[]; // 3. Announcement
  last_seen: string;
  transport: TransportMode;
  peers_connected: string[]; // IDs of peers currently communicating with
  active_comm_summary: string; // Human-readable communication status
  diagnostic_reason: string;
  diagnostic_suggestion: string;
  container_config?: ContainerInternalConfig;
  // 用户组 (team): verified membership from the account's signed
  // assignment. Empty means 未归属 (unassigned) — old devices, devices
  // without an assignment, claims without a valid assignment.
  team_id?: string;
  team_name?: string;

}

export interface MeshZone {
  zone_id: string;
  zone_name: string;
  zone_code: string;
  environment_type: string;
  location_label: string;
  geo_lat: number;
  geo_lng: number;
  geo_coord_label: string;
  description: string;
  position_3d: [number, number, number];
}

export interface MeshTeamSummary {
  team_id: string;
  team_name: string;
  /** 口径固定: registered = online + offline (computed server-side). */
  registered: number;
  online: number;
  offline: number;
  geo_summary: string;
  /** True for the synthetic 未归属 row (empty team_id). */
  unassigned?: boolean;
}

export interface MeshApiResponse {
  account_id: string;
  network_name: string;
  roster_version: number;
  generated_at: string;
  discovery_status: 'connected' | 'disconnected_cached';
  is_cached: boolean;
  last_sync_at: string;
  retry_in_seconds: number | null;
  zones: MeshZone[];
  members: MeshMember[];
  /** Group summaries (one per registered team + the 未归属 row). */
  teams?: MeshTeamSummary[];
}

// The prototype's demo scenarios were removed: the product shows the real
// roster only. A dashboard that can paint fiction is a dashboard that lies.
