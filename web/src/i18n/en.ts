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
  'skeleton.rosterPending': 'Device roster pending',
  'skeleton.slot1': 'Online nodes / roster total',
  'skeleton.slot2': 'Network up/down rate',
  'skeleton.slot3': 'Total traffic & channel mix',
  'skeleton.slot4': 'Self-hosted anchor',

  'strip.prompt1': 'Enter the panel credential to load data · printed by the discovery node at startup (',
  'strip.prompt2': ') — keep it private',

  'status.online': 'online',
  'status.notConnected': 'Not connected',
  'status.cached': 'Cached',
  'status.live': 'Live',

  'banner.title': 'Discovery node unreachable · showing cached data',
  'banner.unaffected': 'Established peer-to-peer links are unaffected. ',
  'banner.retryTail': ' until automatic retry.',
  'banner.retry': 'Retry now',

  'nav.standard': 'Probe console',
  'nav.topology': '3D Topology',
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
};
