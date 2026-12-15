import {zh} from './src/i18n/zh.ts';
import {en} from './src/i18n/en.ts';
import {writeFileSync, readFileSync} from 'node:fs';
const rows = `
common.cancel|取消|キャンセル|Cancelar
common.close|關閉|閉じる|Cerrar
common.local|本機|ローカル|Local
common.loadData|載入資料|読み込む|Cargar datos
common.saveAndConnect|儲存並連線|保存して接続|Guardar y conectar
onboarding.addNetwork|新增網路|ネットワークを追加|Añadir red
onboarding.subtitle|透過接入點位址與面板憑證，連上私人網路。|アクセスポイントのアドレスとパネル認証情報でプライベートネットワークに接続します。|Conéctate a una red privada con la dirección del punto de acceso y la credencial del panel.
form.name|網路名稱|ネットワーク名|Nombre de la red
form.nameOptional|選填 · 留空自動命名|任意 · 空欄の場合は自動設定|Opcional · Se asigna si se deja en blanco
form.namePlaceholder|例如：正式環境 · 辦公室|例：本番環境・オフィス|Ej.: Producción · Oficina
form.base|接入點位址|アクセスポイントの URL|URL del punto de acceso
form.baseHover|探索節點的公開位址；若與面板在同一台主機上，請留空|検出ノードの公開 URL。パネルと同じホストの場合は空欄にします|URL pública del nodo de descubrimiento. Déjala en blanco si el panel está en el mismo equipo.
form.basePlaceholder|http://192.168.1.10:8080（留空為本機）|http://192.168.1.10:8080（空欄はローカル）|http://192.168.1.10:8080 (vacío: local)
form.credential|面板憑證|パネル認証情報|Credencial del panel
form.credentialHover|透過 X-Panel-Token 標頭傳送，不寫入網址|X-Panel-Token ヘッダーで送信し、URL には含めません|Se envía en la cabecera X-Panel-Token, nunca en la URL
form.credentialPlaceholder|貼上面板權杖|パネルトークンを貼り付け|Pega el token del panel
form.errCredential|請輸入面板憑證|パネル認証情報を入力してください|Introduce la credencial del panel
form.errBase|接入點位址須以 http:// 或 https:// 開頭|URL は http:// または https:// で始めてください|La URL debe empezar por http:// o https://
switcher.title|切換網路|ネットワークを切り替え|Cambiar de red
switcher.select|選擇網路|ネットワークを選択|Elegir red
switcher.remove|移除此網路|このネットワークを削除|Eliminar esta red
switcher.removeAria|移除網路 {name}|ネットワーク {name} を削除|Eliminar la red {name}
switcher.add|新增網路|ネットワークを追加|Añadir red
skeleton.title|尚未連線|未接続|Sin conexión
skeleton.hint|在頂端輸入面板憑證以載入資料。|上部にパネル認証情報を入力してデータを読み込みます。|Introduce la credencial del panel en la barra superior para cargar los datos.
skeleton.pending|等待載入|読み込み待ち|Pendiente
skeleton.rosterPending|裝置清單等待載入|デバイス一覧の読み込み待ち|Lista de dispositivos pendiente
skeleton.slot1|線上裝置 / 裝置總數|オンライン / 全デバイス|En línea / Total
skeleton.slot2|全網即時上下行速率|送受信速度|Velocidad de la red
skeleton.slot3|累計流量與通道分布|総通信量と経路|Tráfico y rutas
skeleton.slot4|中繼節點|中継ノード|Nodo de retransmisión
strip.prompt1|輸入面板憑證以載入資料 · 啟動探索節點的終端機會印出 |パネル認証情報を入力してください。検出ノードの起動時に端末に表示される |Introduce la credencial que aparece en la terminal al iniciar el nodo de descubrimiento (
strip.prompt2|，請勿外傳| は他人に共有しないでください。|). No la compartas.
status.online|線上|オンライン|En línea
status.offline|離線|オフライン|Sin conexión
status.anchor|錨點|アンカー|Ancla
status.member|成員|メンバー|Miembro
status.legend|裝置角色與連線狀態|デバイスの役割と接続状態|Rol y estado del dispositivo
status.heartbeat|心跳狀態|ハートビート|Latido
status.noEndpoint|未公告直連端點|直接接続先の通知なし|Sin destino directo anunciado
status.noEndpointHint|未公告直連端點，無法據此判斷中繼是否可達。|直接接続先の通知がありません。中継経由で到達できるかは不明です。|No se ha anunciado un destino directo. Se desconoce si hay acceso por retransmisión.
status.rateLimited|請求受限|リクエスト制限中|Límite de solicitudes
status.notConnected|未連線|未接続|Sin conexión
status.cached|快取|キャッシュ|Caché
status.live|即時|ライブ|En vivo
banner.title|探索節點連線中斷 · 目前顯示快取資料|検出ノードに接続できません。キャッシュを表示中|Nodo de descubrimiento inaccesible. Se muestran datos en caché
banner.unaffected|既有的點對點連線不受影響。|既存の P2P 接続に影響はありません。|Las conexiones P2P existentes no se ven afectadas.
banner.retryTail|後自動重試。|後に自動で再試行します。| para el siguiente intento.
banner.retry|立即重試|今すぐ再試行|Reintentar ahora
banner.rateLimit|請求過於頻繁，面板暫時限流。|リクエストが多いため一時的に制限されています。|Demasiadas solicitudes. El panel está limitado temporalmente.
banner.tokenLimit|憑證驗證失敗次數過多，請檢查面板憑證。|認証の失敗回数が上限に達しました。認証情報を確認してください。|Demasiados intentos fallidos. Revisa la credencial del panel.
banner.retryIn|{seconds} 秒後自動重試。|{seconds} 秒後に自動で再試行します。|Reintento automático en {seconds} s.
banner.retrying|正在自動重試…|再試行中…|Reintentando…
banner.snapshot|目前顯示上次同步的快照（v{version}）。|前回の同期データ（v{version}）を表示中。|Se muestra la última captura sincronizada (v{version}).
probe.start|立即探測|今すぐ計測|Medir ahora
probe.running|探測中…|計測中…|Midiendo…
probe.waiting|等待重試|再試行待ち|Reintento pendiente
nav.standard|裝置|デバイス|Dispositivos
nav.topology|連線關係|接続関係|Conexiones
nav.menu|開啟導覽選單|ナビゲーションを開く|Abrir navegación
nav.intensity|流光強度|背景の強度|Intensidad
nav.intensityHover|調整背景流光動畫強度|背景アニメーションの強度を調整|Ajustar la intensidad de la animación de fondo
theme.light|淺色|ライト|Claro
theme.dark|深色|ダーク|Oscuro
theme.auto|自動|自動|Auto
theme.toggleAria|切換主題|テーマを切り替え|Cambiar tema
theme.titleLight|主題：淺色（切換為深色）|ライト（ダークに変更）|Tema claro (cambiar a oscuro)
theme.titleDark|主題：深色（切換為自動）|ダーク（自動に変更）|Tema oscuro (cambiar a automático)
theme.titleAuto|主題：自動（切換為淺色）|自動（ライトに変更）|Tema automático (cambiar a claro)
sync.title|同步 /api/mesh|/api/mesh を同期|Sincronizar /api/mesh
settings.title|設定|設定|Ajustes
settings.language|語言|言語|Idioma
settings.theme|主題|テーマ|Tema
settings.guide|使用指南|接続手順|Guía de conexión
settings.guide1|啟動探索節點。|検出ノードを起動します。|Inicia el nodo de descubrimiento.
settings.guide2|終端機會印出面板權杖（panel token）。|端末にパネルトークン（panel token）が表示されます。|La terminal mostrará el token del panel.
settings.guide3|填入接入點位址與面板憑證。|アクセスポイントの URL とパネル認証情報を入力します。|Introduce la URL y la credencial del panel.
settings.guide4|儲存並連線。|保存して接続します。|Guarda y conecta.
modal.title|新增網路|ネットワークを追加|Añadir red
boundary.title|/api/mesh 即時回應與功能範圍|/api/mesh の応答と機能の範囲|Respuesta de /api/mesh y alcance del producto
boundary.backStandard|返回標準面板|標準パネルに戻る|Volver al panel
boundary.toTopology|開啟 3D 拓撲|3D トポロジーを開く|Abrir topología 3D
boundary.getRoster|GET /api/mesh（即時裝置清單）|GET /api/mesh（デバイス一覧）|GET /api/mesh (lista en vivo)
boundary.part1Title|第一部分：已驗證的核心功能|第 1 部：検証済みの基本機能|Parte 1: funciones principales verificadas
boundary.part1Intro|以下功能已在 cmesh 核心中驗證：|cmesh のコアで検証された機能：|Funciones verificadas en el núcleo de cmesh:
boundary.cap1|使用者空間私人網路（不需要 root、CAP_NET_ADMIN 或 TUN）|ユーザー空間のプライベートネットワーク（root、CAP_NET_ADMIN、TUN 不要）|Red privada en espacio de usuario, sin root, CAP_NET_ADMIN ni TUN
boundary.cap2|探索中繼節點與裝置清單（account_id / roster_version / endpoints）|中継ノードとデバイスの検出（account_id / roster_version / endpoints）|Descubrimiento de nodos y dispositivos (account_id / roster_version / endpoints)
boundary.cap3|容器間點對點加密訊息|コンテナ間の暗号化 P2P メッセージ|Mensajes P2P cifrados entre contenedores
boundary.cap4|大型檔案分塊串流傳輸與 SHA-256 驗證|大容量ファイルの分割転送と SHA-256 検証|Transferencia de archivos por bloques y verificación SHA-256
boundary.cap5|按需測量往返延遲（RTT），不虛構背景紀錄|必要に応じた RTT 計測（架空の履歴なし）|Medición de RTT bajo demanda, sin historial simulado
boundary.cap6|僅可執行允許清單中的遠端命令|許可リストにあるリモートコマンドのみ実行|Ejecución remota solo de comandos permitidos
boundary.part2Title|第二部分：預留功能（未實作）|第 2 部：今後の機能（未実装）|Parte 2: funciones previstas, aún no disponibles
boundary.reserved1Title|邀請碼管理|招待コードの管理|Gestión de invitaciones
boundary.reserved1Desc|：一鍵加入、到期與撤銷|：参加、有効期限、取り消し|: acceso, caducidad y revocación
boundary.reserved2Title|一機多網|複数ネットワークの同時利用|Varias redes por dispositivo
boundary.reserved2Desc|：面板可切換網路，同時掛載多個隔離網路仍為預留功能|：パネルでの切り替えは可能ですが、複数の独立ネットワークへの同時接続は未実装です|: se puede cambiar de red en el panel, pero el acceso simultáneo a redes aisladas sigue pendiente
boundary.reserved3Title|單檔內嵌發行|単一ファイルでの配布|Distribución en un único archivo
boundary.reserved3Desc|：透過 Go go:embed 將前端編譯至單一執行檔|：Go の go:embed でフロントエンドを実行ファイルに組み込み|: integración de la interfaz en el binario con go:embed de Go
data.defaultNetwork|預設網路|既定のネットワーク|Red predeterminada
data.errCredentialRejected|面板憑證遭拒|パネル認証情報が拒否されました|Credencial del panel rechazada
data.errUnreachable|無法連線至接入點，請檢查位址與網路|アクセスポイントに接続できません。URL とネットワークを確認してください|No se puede acceder al punto de acceso. Comprueba la URL y la red.
settings.native|简体|English|繁體|日本語|Español
meta.title|cmesh · 组网探针台|cmesh · Network monitor|cmesh · 網路監測台|cmesh · ネットワーク監視|cmesh · Monitor de red
meta.description|私有网络设备、心跳状态与 3D 拓扑|Private network devices, heartbeat status and 3D topology|私人網路裝置、心跳狀態與 3D 拓撲|プライベートネットワークのデバイス、ハートビート、3D トポロジー|Dispositivos, latidos y topología 3D de la red privada
boundary.heading|接口与功能范围|API and product scope|介面與功能範圍|API と機能の範囲|API y alcance del producto
geo.unknown|未登记|Not reported|未登記|未登録|Sin registrar
geo.time|当地约 {time}|Local ≈ {time}|當地約 {time}|現地 約 {time}|Local ≈ {time}
geo.estimate|按经度估算 UTC{offset}，不含夏令时|Longitude estimate: UTC{offset}, excluding daylight saving time|依經度估算 UTC{offset}，不含日光節約時間|経度から推定した UTC{offset}（夏時間を除く）|Estimación por longitud: UTC{offset}, sin horario de verano
rtt.session|本面板会话内观测 · {count} 次|Observed in this panel session · {count}|本面板工作階段內觀測 · {count} 次|このパネルセッションで観測 · {count} 件|Observado en esta sesión del panel · {count}
rtt.last|最近 RTT {value}|Last RTT {value}|最近 RTT {value}|直近の RTT {value}|Último RTT {value}
rtt.empty|本面板会话内暂无 RTT 观测|No RTT observed in this panel session|本面板工作階段尚無 RTT 觀測|このパネルセッションの RTT 観測なし|Sin RTT observado en esta sesión del panel
rtt.range|成员到锚点 · 最近 {limit} 次以内 · 最低 {min} / 最高 {max}|Member to anchor · Up to {limit} latest samples · Min {min} / Max {max}|成員到錨點 · 最近最多 {limit} 筆 · 最低 {min} / 最高 {max}|メンバーからアンカーまで · 直近最大 {limit} 件 · 最小 {min} / 最大 {max}|Miembro al ancla · Hasta {limit} muestras recientes · Mín. {min} / Máx. {max}
copy.id|复制设备 ID|Copy device ID|複製裝置 ID|デバイス ID をコピー|Copiar ID del dispositivo
copy.endpoint|复制端点|Copy endpoint|複製端點|接続先をコピー|Copiar destino
copy.success|已复制|Copied|已複製|コピーしました|Copiado
copy.error|复制失败|Copy failed|複製失敗|コピー失敗|No se pudo copiar
dash.unmeasured|未采集|Not collected|未收集|未収集|Sin datos
dash.unassigned|未归属|Unassigned|未指派|未割り当て|Sin grupo
dash.title|组网探针台|Network monitor|網路監測台|ネットワーク監視|Monitor de red
dash.runtime|运行时指标：未采集|Runtime metrics not collected|未收集執行階段指標|稼働指標は未収集|Sin métricas de ejecución
dash.runtimeHint|不采集 CPU 使用率、内存使用率、磁盘使用率、流量或 SLA|CPU, memory and disk use, traffic and SLA are not collected|未收集 CPU、記憶體及磁碟使用率、流量或 SLA|CPU・メモリ・ディスク使用率、通信量、SLA は未収集|No se recopilan el uso de CPU, memoria y disco, el tráfico ni el SLA
dash.grid|卡片矩阵|Cards|卡片|カード|Tarjetas
dash.list|流式列表|List|清單|リスト|Lista
dash.unsynced|未同步|Not synced|未同步|未同期|Sin sincronizar
dash.out|出站|Outbound|傳出|送信|Salida
dash.in|入站|Inbound|傳入|受信|Entrada
dash.total|周期累计吞吐|Period total|期間總計|期間合計|Total del período
dash.noAnchor|未发现锚点|No anchor found|未找到錨點|アンカーなし|Sin ancla
dash.map|网络地图|Network map|網路地圖|ネットワーク地図|Mapa de red
dash.team|用户组|Groups|群組|グループ|Grupos
dash.teams|全部组|All groups|所有群組|全グループ|Todos los grupos
dash.zones|全部区域|All regions|所有區域|全地域|Todas las regiones
dash.search|搜索节点 / 地区 / IP...|Node, city or IP|節點、地區或 IP|ノード・地域・IP|Nodo, región o IP
dash.all|全部|All|全部|すべて|Todos
dash.noEndpoint|无端点|No endpoint|無端點|接続先なし|Sin destino
dash.hasEndpoint|有端点|Endpoint announced|已公告端點|接続先あり|Con destino
dash.hide2d|收起拓扑简图|Hide topology|收合拓撲圖|構成図を閉じる|Ocultar topología
dash.show2d|2D 拓扑简图|2D topology|2D 拓撲圖|2D 構成図|Topología 2D
dash.topology|2D 组网连通关系简图|Network connections|網路連線關係|接続の概要|Conexiones de red
dash.details|设备详情|Device details|裝置詳情|デバイス詳細|Detalles
dash.empty|没有匹配的设备|No matching devices|沒有相符的裝置|該当するデバイスなし|Sin dispositivos coincidentes
dash.locate|3D 定位|Locate in 3D|3D 定位|3D で表示|Ver en 3D
detail.state|组网状态|Network status|網路狀態|ネットワーク状態|Estado de la red
detail.membership|成员关系|Membership|成員資格|所属|Pertenencia
detail.registered|在册|Registered|已登錄|登録済み|Registrados
detail.endpoints|公告入站端点|Announced endpoints|已公告的輸入端點|通知された接続先|Destinos anunciados
detail.transport|传输通道|Transport|傳輸通道|通信経路|Transporte
detail.unavailable|不可用|Unavailable|無法使用|利用不可|No disponible
detail.direct|直连|Direct|直連|直接接続|Directo
detail.relay|中转|Relay|中繼|中継|Retransmisión
detail.pending|仅出站|Outbound only|僅傳出|送信のみ|Solo salida
detail.readOnly|只读名册|Read-only roster|唯讀清單|読み取り専用|Solo lectura
detail.rosterHint|已在网络名册中 · 即使离线或无端点仍属本网|Devices remain registered even when offline or without endpoints|裝置離線或沒有端點時仍在清單內|オフラインや接続先なしでも登録は維持されます|Sin conexión o sin destinos, el dispositivo sigue registrado
detail.endpoint|端点|Endpoint|端點|接続先|Destino
detail.lastSeen|最后在线|Last seen|最後上線|最終接続|Última conexión
detail.unknown|未知|Unknown|未知|不明|Desconocido
env.title|运行环境（成员签名自报）|Environment (signed report)|執行環境（成員簽署回報）|実行環境（署名済み）|Entorno (informe firmado)
env.hint|成员启动时以签名 announce 上报，面板不代为采集|Reported by the member in its signed startup announcement|由成員啟動時簽署並回報|起動時にメンバーが署名付きで報告|El miembro lo declara y firma al iniciar
env.build|客户端构建|Client build|用戶端版本|クライアントビルド|Versión del cliente
env.runtime|容器运行时（探测）|Detected runtime|偵測到的執行環境|検出されたランタイム|Entorno detectado
env.bare|裸机（未检测到容器标记）|No container detected|未偵測到容器|コンテナ未検出|Sin contenedor detectado
env.privileges|进程权限（实测）|Process privileges|程序權限|プロセス権限|Permisos del proceso
env.root|root 运行|Running as root|以 root 執行|root で実行|Ejecución como root
env.user|非 root（用户态）|Non-root|非 root（使用者空間）|非 root|Sin root
env.kernel|内核特权依赖（实测）|Kernel privileges|核心特權|カーネル権限|Privilegios del núcleo
env.yes|有|Yes|有|あり|Sí
env.no|无|No|無|なし|No
env.enabled|可开|Available|可開啟|利用可能|Disponible
env.disabled|不可开|Unavailable|無法開啟|利用不可|No disponible
env.target|构建目标|Build target|建置目標|ビルド対象|Plataforma
env.limit|cgroup 内存上限|cgroup memory limit|cgroup 記憶體上限|cgroup メモリ上限|Límite de memoria de cgroup
env.host|主机名|Hostname|主機名稱|ホスト名|Nombre del equipo
env.cores|逻辑核数|Logical CPUs|邏輯核心數|論理コア数|Núcleos lógicos
env.memory|内存总量|Total memory|記憶體總量|総メモリ|Memoria total
env.disk|磁盘总量（状态目录所在盘）|Disk capacity (state directory)|磁碟容量（狀態目錄所在磁碟）|ディスク容量（状態ディレクトリ）|Capacidad del disco de estado
env.path|工作目录|Working directory|工作目錄|作業ディレクトリ|Directorio de trabajo
diag.title|状态原因与建议|Diagnostics|狀態原因與建議|診断と推奨事項|Diagnóstico y recomendaciones
diag.reason|状态原因|Reason|狀態原因|原因|Motivo
diag.action|建议动作|Suggested action|建議動作|推奨操作|Acción sugerida
map.summary|三维名册视图：{count} 台设备，{online} 台在线，{anchors} 台锚点|3D roster: {count} devices, {online} online, {anchors} anchors|3D 清單：{count} 台裝置，{online} 台線上，{anchors} 台錨點|3D 一覧：全 {count} 台、オンライン {online} 台、アンカー {anchors} 台|Vista 3D: {count} dispositivos, {online} en línea, {anchors} anclas
map.globe|全球地理视图|Globe|全球地理檢視|地球儀|Globo
map.lab|等距沙盘|Isometric map|等距沙盤|立体マップ|Mapa isométrico
map.overview|全球总览|Overview|全球總覽|世界全体|Vista global
map.back|返回上级|Back|返回上層|戻る|Volver
map.locations|全球节点定位|Locations|節點位置|ノードの位置|Ubicaciones
map.focus|点击定位至 {city}|Locate {city}|前往 {city}|{city} に移動|Localizar {city}
map.lock|已锁定地理坐标|Location locked|已鎖定座標|位置を固定|Ubicación fijada
map.cluster|区域聚合圆环|Region cluster|區域叢集|地域クラスター|Agrupación regional
map.expand|点击或放大散开|Zoom in to expand|放大以展開|拡大して展開|Ampliar para desplegar
map.collapse|收起聚合|Collapse cluster|收合叢集|まとめる|Agrupar
map.controls|展开全球地理视图控制栏|Show controls|展開控制列|操作パネルを表示|Mostrar controles
map.hideControls|收起控制栏 (纯净视图)|Hide controls|收合控制列|操作パネルを隠す|Ocultar controles
map.apac|亚太区 (港/日/新)|Asia Pacific|亞太地區|アジア太平洋|Asia-Pacífico
map.europe|欧洲区 (德/瑞)|Europe|歐洲|ヨーロッパ|Europa
map.scale|节点体积|Node size|節點大小|ノードサイズ|Tamaño del nodo
map.explode|护罩拆解|Enclosure lift|護罩高度|カバーの高さ|Altura de cubierta
map.spinOn|地球自转: 开|Rotation on|自轉：開|自転オン|Rotación activa
map.spinOff|地球自转: 关|Rotation off|自轉：關|自転オフ|Rotación inactiva
map.hideLabels|隐藏标签|Hide labels|隱藏標籤|ラベルを隠す|Ocultar etiquetas
map.showLabels|显示标签|Show labels|顯示標籤|ラベルを表示|Mostrar etiquetas
map.pulsesOn|飞线脉冲: 开|Pulses on|脈衝：開|パルスあり|Pulsos activos
map.pulsesOff|飞线脉冲: 静默|Pulses off|脈衝：關|パルスなし|Pulsos inactivos
map.reset|重置全球视角|Reset view|重設視角|視点をリセット|Restablecer vista
inspect.overview|第 1 层：全网概览|1 · Overview|第 1 層：全網概覽|1 · 全体概要|1 · Resumen
inspect.regions|地理区域|Regions|地理區域|地域|Regiones
inspect.inRegion|区域内节点|Regional nodes|區域內節點|地域内ノード|Nodos de la región
inspect.roster|在册节点|Registered nodes|已登錄節點|登録済みノード|Nodos registrados
inspect.actions|容器间直接操作|Container operations|容器間操作|コンテナ間の操作|Operaciones entre contenedores
inspect.cli|消息、文件和命令操作请使用 cmesh CLI|Use the cmesh CLI for messages, files and commands|訊息、檔案與命令操作請使用 cmesh CLI|メッセージ、ファイル、コマンドには cmesh CLI を使用します|Usa la CLI de cmesh para mensajes, archivos y comandos
inspect.plane|用户态数据面|Userspace data plane|使用者空間資料層|ユーザー空間データプレーン|Plano de datos de usuario
inspect.diagnostics|网络诊断与同步状态|Diagnostics and sync|網路診斷與同步狀態|診断と同期状態|Diagnóstico y sincronización
inspect.discovery|发现节点|Discovery node|探索節點|検出ノード|Nodo de descubrimiento
inspect.connected|发现节点已连接|Connected to discovery node|已連上探索節點|検出ノードに接続済み|Nodo de descubrimiento conectado
inspect.disconnected|发现节点失联 · 自动重连中|Discovery node offline · Reconnecting|探索節點離線 · 重新連線中|検出ノードに再接続中|Nodo inaccesible · Reconectando
inspect.source|数据来源|Data source|資料來源|データソース|Origen de datos
inspect.time|快照时间|Snapshot time|快照時間|取得時刻|Hora de captura
inspect.retry|自动重试|Automatic retry|自動重試|自動再試行|Reintento automático
inspect.noRetry|无需重试 (同步正常)|Synced, no retry needed|已同步，無需重試|同期済み、再試行不要|Sincronizado, sin reintento
probe.failed|拨号失败（服务端未给出原因）|Dial failed without a reason|撥號失敗，伺服器未提供原因|接続失敗（理由なし）|Conexión fallida sin motivo indicado
probe.title|探测 · 到锚点延迟|Latency to anchor|探測 · 到錨點延遲|アンカーまでの遅延|Latencia al ancla
probe.heartbeat|上一心跳往返实测|Last heartbeat RTT|上次心跳的往返時間|前回のハートビート RTT|RTT del último latido
probe.initial|首个心跳完成后出现|Available after the first heartbeat|首個心跳完成後顯示|初回のハートビート後に表示|Disponible tras el primer latido
probe.none|暂无测量|No measurement|尚無測量|未計測|Sin medición
probe.anchor|锚点本次实拨|Anchor dial|錨點實測|アンカーからの計測|Medición desde el ancla
probe.hint|由锚点向成员公告的端点发起一次 QUIC 直连并计时|Time a QUIC connection from the anchor to the announced endpoint|由錨點測量至成員公告端點的 QUIC 連線時間|アンカーから通知された接続先への QUIC 接続時間を計測|Mide la conexión QUIC del ancla al destino anunciado
probe.raw|原始值 {value} 微秒 · 成员逐心跳测量|Raw: {value} µs · Measured by the member per heartbeat|原始值 {value} 微秒 · 由成員逐次心跳測量|実測値 {value} µs · メンバーが各ハートビートで計測|Valor original: {value} µs · Medido por el miembro en cada latido
server.zone|私有中转网络 · 本部署|Private network · Self-hosted|私人中繼網路 · 本機部署|プライベートネットワーク・自前運用|Red privada · Alojamiento propio
server.environment|私有部署 (Self-Hosted Deployment)|Self-hosted deployment|自行部署|自前運用|Alojamiento propio
server.noGeo|地理未登记 · 节点未上报位置|No location reported|節點未回報位置|位置情報なし|Ubicación no indicada
server.none|地理未登记 · cmesh 不采集位置信息|No locations reported|尚未回報位置|位置報告なし|Sin ubicaciones declaradas
server.some|部分采集 · 其余节点未登记|Some locations reported|部分節點已回報位置|一部の位置のみ報告済み|Ubicaciones parciales
server.all|已采集 · {count} 节点上报|Locations reported: {count}|已回報位置：{count}|位置報告済み：{count}|Ubicaciones declaradas: {count}
server.anchor|公网可达锚点 · 发现节点|Public anchor · Discovery node|公開錨點 · 探索節點|公開アンカー・検出ノード|Ancla pública · Nodo de descubrimiento
server.roster|名册分发与端点协调|Roster distribution and endpoint coordination|清單發佈與端點協調|一覧配布と接続先の調整|Distribución de la lista y coordinación de destinos
server.direct|已公告直连端点 · 可被点对点直连|Direct endpoint announced|已公告直連端點|直接接続先を通知済み|Destino directo anunciado
server.reachable|直连可达|Directly reachable|可直接連線|直接接続可能|Accesible directamente
server.relay|仅出站受限 · 无直连端点，经锚点中转|Outbound only · No direct endpoint, via anchor|僅傳出 · 無直連端點，經錨點中繼|送信のみ・直接接続先なし、アンカー経由|Solo salida · Sin destino directo, vía ancla
server.via|经锚点中转可达|Reachable via anchor|可經錨點連線|アンカー経由で接続可能|Accesible vía ancla
server.offline|当前离线 · 仍保留名册席位|Offline · Still registered|目前離線 · 仍在清單|オフライン・登録維持|Sin conexión · Sigue registrado
server.retained|离线（仍在名册）|Offline (registered)|離線（仍在清單）|オフライン（登録済み）|Sin conexión (registrado)
server.check|检查该设备是否仍在运行并已公告端点；离线设备保留名册席位，不会被除名。|Check that the device is running and announcing endpoints. Offline devices stay registered.|請檢查裝置是否運作並公告端點。離線裝置仍在清單內。|稼働状態と接続先の通知を確認してください。オフラインでも登録は維持されます。|Comprueba si el dispositivo funciona y anuncia destinos. Sin conexión sigue registrado.
server.missing|该设备没有公告任何直连端点，其他成员无法直接拨它。|No direct endpoint announced. Other members cannot dial this device directly.|裝置未公告直連端點，其他成員無法直接連線。|直接接続先がないため他のメンバーから直接接続できません。|No hay destino anunciado para conexiones directas de otros miembros.
server.listen|在该设备上以 --listen 启动以公告直连端点；否则流量需经锚点中转。|Start with --listen to announce a direct endpoint, otherwise traffic uses the anchor.|以 --listen 啟動以公告直連端點，否則流量須經錨點中繼。|--listen で直接接続先を通知します。それ以外はアンカー経由です。|Inicia con --listen para anunciar un destino directo. De lo contrario el tráfico pasa por el ancla.
server.announced|该设备已公告 {count} 个直连端点。|Direct endpoints announced: {count}.|裝置已公告 {count} 個直連端點。|直接接続先を {count} 件通知済みです。|Destinos directos anunciados: {count}.
server.p2p|可直接点对点直连；无需中转。|Direct P2P is available without a relay.|可直接點對點連線，不需中繼。|中継なしで P2P 接続できます。|Conexión P2P directa disponible sin retransmisión.
server.offlineSince|设备当前离线，最后在线|Offline, last seen|裝置目前離線，最後上線|オフライン、最終接続|Sin conexión, última vez en línea:
lite.version|名册版本|Roster version|清單版本|一覧のバージョン|Versión
lite.time|数据时间|Updated|資料時間|更新日時|Actualizado
lite.connecting|正在连接发现节点…|Connecting to discovery node…|正在連線至探索節點…|検出ノードに接続中…|Conectando con el nodo de descubrimiento…
lite.offline|离线设备|Offline devices|離線裝置|オフライン|Sin conexión
lite.endpoints|已公告端点|Announced endpoints|已公告端點|通知済み接続先|Destinos anunciados
lite.roster|设备名册|Device roster|裝置清單|デバイス一覧|Dispositivos
lite.status|状态|Status|狀態|状態|Estado
lite.id|设备 ID|Device ID|裝置 ID|デバイス ID|ID del dispositivo
lite.empty|名册里还没有设备。|No devices registered.|尚未登錄任何裝置。|登録デバイスはありません。|No hay dispositivos registrados.
lite.foot|离线设备仍属于名册，掉线不会除名。|Offline devices remain registered.|離線裝置仍保留在清單內。|オフラインでも登録は維持されます。|Los dispositivos sin conexión siguen registrados.
lite.required|需要面板令牌|Panel token required|需要面板權杖|パネルトークンが必要です|Se necesita el token del panel
lite.gate|面板令牌在启动发现节点的终端里打印。仅用于读取本网络状态，请勿外传。|The terminal prints the panel token when the discovery node starts. It grants read access to this network. Keep it private.|探索節點啟動時，終端機會印出面板權杖。僅供讀取網路狀態，請勿外傳。|検出ノードの起動時に端末に表示されるトークンでネットワーク状態を読み取ります。他人に共有しないでください。|El token aparece en la terminal al iniciar el nodo de descubrimiento. Permite consultar el estado de la red. No lo compartas.
lite.connect|连接|Connect|連線|接続|Conectar
lite.now|刚刚|Just now|剛剛|たった今|Ahora mismo
lite.connected|已连接|Connected|已連線|接続済み|Conectado
lite.failed|连接失败|Connection failed|連線失敗|接続失敗|Conexión fallida
lite.retry|无法连接发现节点，正在重试…|Cannot reach the discovery node. Retrying…|無法連線至探索節點，正在重試…|検出ノードに接続できません。再試行中…|Nodo inaccesible. Reintentando…
lite.wait|等待面板令牌。|Waiting for panel token.|等待面板權杖。|パネルトークン待ち。|Esperando el token del panel.
`;
const dicts = {zh:{},en:{},zhTW:{},ja:{},es:{}};
for(const line of rows.trim().split('\n')) {
  if (!line) continue;
  const [key,...values]=line.split('|');
  if(values.length===3)values.unshift(zh[key],en[key]);
  if(values.length!==5||values.some(v=>!v)||dicts.zh[key])throw Error(key);
  Object.values(dicts).forEach((d,i)=>d[key]=values[i]);
}
for(const key of Object.keys(zh)) if(!dicts.zh[key])throw Error(key);
for(const [id,dict] of Object.entries(dicts)) {
  const file=`src/i18n/${id==='zhTW'?'zh-TW':id}.ts`;
  const header=`// SPDX-License-Identifier: AGPL-3.0-or-later\n// Copyright (C) 2026 muzimu217\n\n`;
  let text=header+(id==='zh'?'export const zh = {\n':`import type { Dict } from './zh';\n\nexport const ${id}: Dict = {\n`);
  let group;
  for(const [key,v] of Object.entries(dict)) {
    const g=key.split('.')[0];
    if(group && group!==g)text+='\n';
    group=g;
    text+=`  '${key}': '${v.replaceAll("'","\\'")}',\n`;
  }
  writeFileSync(file,text+'};\n'+(id==='zh'?'\nexport type Dict = typeof zh;\n':''));
}
