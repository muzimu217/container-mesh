import {zh} from './src/i18n/zh.ts';
import fs from 'node:fs';
function convert(component, changes, skip=[]) {
  const file=`src/components/${component}.tsx`, fn=component.startsWith('Min')?'translate':'t';
  const pairs=Object.entries(zh).sort((a,b)=>b[1].length-a[1].length);
  const out=fs.readFileSync(file,'utf8').split('\n').map((line,i)=>{
    const n=i+1;
    if(skip.includes(n))return line;
    const change=changes[n];
    if(change!=null) line=Array.isArray(change)?line.replace(...change):change?line.match(/^\s*/)[0]+change:'';
    if(!/\p{Script=Han}/u.test(line)||/^\s*(\/\/|\{\/\*|\*)/.test(line))return line;
    for(const [k,v] of pairs){
      if(!/\p{Script=Han}/u.test(v)||!line.includes(v)) continue;
      const tr=`${fn}('${k}')`;
      line=line.replaceAll(`'${v}'`,tr).replaceAll(`"${v}"`,`{${tr}}`).replaceAll(v,`{${tr}}`);
    }
    return line;
  });
  fs.writeFileSync(file,out.join('\n'));
}
convert('MinimalistProbeDashboard',{
  286:`title={translate('dash.runtimeHint')}`,330:['在线节点 / 名册总数',`{translate('skeleton.slot1')}`],
  336:['% 在线率','%'],345:[' 台',''],367:'',465:`{translate(meshData.is_cached ? 'status.cached' : 'status.live')}`,
  672:`title={translate('dash.details')}`,783:`{translate('detail.state')}`,821:`? selectedDevice.endpoints.length`,831:`? translate('detail.direct')`,833:`? translate('detail.relay')`,834:`: translate('detail.pending')}`,
  840:'',841:'',952:['：',': '],956:['：',': '],
},[388,389,536]);
convert('IsometricMeshCockpit',{
  8:`import { cityLabel, hasReportedLocation } from '../data/flag';\nimport { useLang } from '../i18n';\nimport { loadCountryRings, loadBlueMarbleImage } from './earthTextureData';`,
  87:'',88:'',89:'',90:'',608:`const { t } = useLang();\n  const canvasMountRef = useRef<HTMLDivElement | null>(null);`,
  1191:`const hasGeo = hasReportedLocation(member);`,
  2416:`aria-label={t('map.summary', { count: members.length, online: members.filter(m => m.online).length, anchors: members.filter(m => m.is_anchor).length })}`,
  2428:['锚点：',`{t('status.anchor')}: `],2431:`{t('status.online')}:`,2435:`{t('status.offline')}:`,
  2452:`title={t('map.globe')}`,2464:`title={t('map.lab')}`,2482:[' 台节点',''],2509:['selectedDevice.geo_city','cityLabel(selectedDevice, t)'],
  2525:`title={t('map.back')}`,2559:`title={\u0060\u0024{t('map.focus', { city: m.geo_city || t('geo.unknown') })} (\u0024{m.geo_coord_label}) · \u0024{memberDisplayName(m)} · \u0024{m.device_id}\u0060}`,
  2562:["m.geo_city.split(' ')[0]",'cityLabel(m, t)'],2571:[`selectedDevice &&`,`selectedDevice && hasReportedLocation(selectedDevice) &&`],2576:['selectedDevice.geo_city','cityLabel(selectedDevice, t)'],
  2647:`const cityShortName = zoneMembers[0] ? cityLabel(zoneMembers[0], t) : zone.zone_code;`,2648:'',2649:'',2650:'',
  2670:"title={`${t('map.cluster')} · ${cityShortName} · ${zoneOnline}/${zoneMembers.length} ${t('status.online')} · ${t('map.expand')}`}",
  2694:'',2695:'',2696:'',2705:['在线',' 在线'],2772:[' 台在线 (已散开)',' 在线'],2781:["zone.geo_coord_label.split('·')[1]?.trim() || zone.zone_code",'zone.zone_code'],2784:['台',''],2797:`title={t('map.collapse')}`,
  2867:"hasEndpoints ? `${t('detail.endpoint')} ${member.endpoints[0]}` : t('status.noEndpoint')",2875:['📍 {member.geo_city}','{cityLabel(member, t)}'],2883:`{cityLabel(member, t)}`,
  3007:`title={t('nav.intensityHover')}`,
});
convert('NestedHierarchyInspector',{
  6:`import { cityLabel } from '../data/flag';\nimport type { RttHistory } from '../data/rtt';\nimport { RttSparkline } from './DeviceReadings';\nimport { MemberStatus } from './MemberStatus';`,
  41:`history: RttHistory;\n  meshData: MeshApiResponse;`,51:`history,\n  meshData,`,
  140:`const renderTransportLabel = (member: MeshMember) => t(member.online ? \u0060detail.\u0024{member.transport}\u0060 : 'detail.unavailable');`,141:'',142:'',143:'',144:'',145:'',146:'',
  163:['第 2 层：','2 · '],171:['第 3 层：','3 · '],219:[' 个区域',''],229:`title={zone.geo_coord_label}`,258:`title={t('dash.locate')}`,
  314:`{cityLabel(member, t)}`,320:['坐标 ',''],349:['完整设备 ID:', 'ID:'],351:['selectedDevice.geo_city','cityLabel(selectedDevice, t)'],
  380:": `${t('detail.lastSeen')}: ${",395:"? selectedDevice.endpoints.join(', ')",400:"? `${t('detail.endpoint')} ${selectedDevice.endpoints.length}`",
  407:`{meshData.is_cached ? t('status.cached') : renderTransportLabel(selectedDevice)}`,408:'',409:'',410:'',411:'',412:'',413:'',417:['Roster v','v'],
  436:["'Cached'","t('status.cached')"],472:`title={t('probe.raw', { value: selectedDevice.rtt_micros })}`,
  485:`<div className="mt-3 text-slate-700"><RttSparkline member={selectedDevice} history={history} /></div>`,
  495:`title={t('probe.hint')}`,506:['锚点实拨',`{t('probe.anchor')}`],518:`title={t('probe.hint')}`,633:[' 核',''],
  669:`title={t('inspect.cli')}`,670:'',671:'',672:'',673:'',678:['Userspace Data Plane',`{t('inspect.plane')}`],692:`<span>`,696:['缓存快照模式',`{t('status.cached')}`],
  719:`? t('inspect.connected')`,720:`: t('inspect.disconnected')}`,726:`{meshData.is_cached ? t('status.cached') : '/api/mesh'}`,
  739:`? t('banner.retryIn', { seconds: meshData.retry_in_seconds })`,748:['诊断说明',`{t('diag.title')}`],
},[341,451,545]);
