// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// English dictionary. Type-checked against the zh keys (Dict), so a missing
// or extra entry fails tsc. Terminology: network / access point / panel
// credential / local / 3D topology / Save & Connect.

import type { Dict } from './zh';

export const en: Dict = {
  'common.cancel': 'Cancel',
  'common.close': 'Close',
  'common.local': 'Local',
  'common.loadData': 'Load data',
  'common.saveAndConnect': 'Save & Connect',

  'onboarding.addNetwork': 'Add Network',
  'onboarding.subtitle': 'Connect to a private network with an access point URL and a panel credential.',

  'form.name': 'Network name',
  'form.nameOptional': 'Optional · named automatically',
  'form.namePlaceholder': 'e.g. Production · Office',
  'form.base': 'Access point URL',
  'form.baseHover': 'Public URL of the discovery node; leave empty when the panel runs on the same host',
  'form.basePlaceholder': 'http://192.168.1.10:8080 (empty = local)',
  'form.credential': 'Panel credential',
  'form.credentialHover': 'Sent as the X-Panel-Token header, never in a URL',
  'form.credentialPlaceholder': 'Paste panel token',
  'form.errCredential': 'Enter the panel credential',
  'form.errBase': 'Access point URL must start with http:// or https://',

  'switcher.title': 'Switch network',
  'switcher.select': 'Select network',
  'switcher.remove': 'Remove network',
  'switcher.removeAria': 'Remove network {name}',
  'switcher.add': 'Add network',

  'skeleton.title': 'Not connected',
  'skeleton.hint': 'Enter the panel credential in the top bar to load data.',
  'skeleton.pending': 'Pending',
  'skeleton.rosterPending': 'Device list pending',
  'skeleton.slot1': 'Online nodes / roster total',
  'skeleton.slot2': 'Network up/down rate',
  'skeleton.slot3': 'Total traffic & channel mix',
  'skeleton.slot4': 'Relay node',

  'strip.prompt1': 'Enter the panel credential to load data · printed by the discovery node at startup (',
  'strip.prompt2': ') — keep it private',

  'status.online': 'online',
  'status.offline': 'offline',
  'status.anchor': 'Anchor',
  'status.member': 'Member',
  'status.legend': 'Device role and online status',
  'status.heartbeat': 'Heartbeat status',
  'status.noEndpoint': 'No direct endpoint announced',
  'status.noEndpointHint': 'No direct endpoint announced. Relay reachability is unknown.',
  'status.rateLimited': 'Rate limited',
  'status.notConnected': 'Not connected',
  'status.cached': 'Cached',
  'status.live': 'Live',

  'banner.title': 'Discovery node unreachable · showing cached data',
  'banner.unaffected': 'Established peer-to-peer links are unaffected. ',
  'banner.retryTail': ' until automatic retry.',
  'banner.retry': 'Retry now',
  'banner.rateLimit': 'Too many requests. The panel is temporarily rate limited.',
  'banner.tokenLimit': 'Too many failed attempts. Check the panel credential.',
  'banner.retryIn': 'Retrying automatically in {seconds}s.',
  'banner.retrying': 'Retrying now…',
  'banner.snapshot': 'Showing the last synced snapshot (v{version}).',
  'probe.start': 'Probe now',
  'probe.running': 'Probing…',
  'probe.waiting': 'Waiting to retry',

  'nav.standard': 'Devices',
  'nav.topology': 'Connections',
  'nav.menu': 'Open navigation menu',
  'nav.intensity': 'Ambient intensity',
  'nav.intensityHover': 'Adjust ambient background animation intensity',

  'theme.light': 'Light',
  'theme.dark': 'Dark',
  'theme.auto': 'Auto',
  'theme.toggleAria': 'Toggle theme',
  'theme.titleLight': 'Theme: Light (click for Dark)',
  'theme.titleDark': 'Theme: Dark (click for Auto)',
  'theme.titleAuto': 'Theme: Auto (click for Light)',

  'sync.title': 'Sync /api/mesh',

  'settings.title': 'Settings',
  'settings.language': 'Language',
  'settings.theme': 'Theme',
  'settings.guide': 'Guide',
  'settings.guide1': 'Start the discovery node.',
  'settings.guide2': 'The terminal prints the panel token.',
  'settings.guide3': 'Enter the access point URL and the panel credential.',
  'settings.guide4': 'Save and connect.',

  'modal.title': 'Add network',

  'boundary.title': 'Live `/api/mesh` responses and product fact boundary verification',
  'boundary.backStandard': 'Back to standard panel',
  'boundary.toTopology': 'Open 3D topology',
  'boundary.getRoster': 'GET /api/mesh (live roster)',
  'boundary.part1Title': 'Part 1: core fact capabilities already verified',
  'boundary.part1Intro':
    'The following capabilities are verified in the `cmesh` core and exposed as real interactive flows in this client\'s container detail inspector:',
  'boundary.cap1': 'Userspace private networking (no root, no CAP_NET_ADMIN, no TUN required)',
  'boundary.cap2': 'Relay nodes and device roster discovery (account_id / roster_version / endpoints)',
  'boundary.cap3': 'Peer-to-peer encrypted messaging between containers (Userspace Message Stream)',
  'boundary.cap4': 'Chunked streaming transfer for large files with SHA-256 verification',
  'boundary.cap5': 'Real on-demand RTT round-trip probing (no fabricated always-on curves)',
  'boundary.cap6': 'Whitelist-gated remote command execution (authorized commands only)',
  'boundary.part2Title': 'Part 2: future product capabilities (UI slots reserved only, never faked)',
  'boundary.reserved1Title': 'Invite-code lifecycle',
  'boundary.reserved1Desc': ': one-click join, expiry and revocation management (slot reserved)',
  'boundary.reserved2Title': 'One device, multiple networks',
  'boundary.reserved2Desc':
    ': one client mounting several isolated networks at once (top-bar network switching is live; multiple mounts per client remain reserved)',
  'boundary.reserved3Title': 'Single-file distribution with zero external dependencies',
  'boundary.reserved3Desc': ': the frontend is compiled into a single binary via Go `go:embed`',

  'data.defaultNetwork': 'Default network',
  'data.errCredentialRejected': 'Panel credential rejected',
  'data.errUnreachable': 'Cannot reach the access point; check the URL and your network',
};
