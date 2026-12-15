# FRONTEND-PLAN · 连屿 Web 前端路线

> 维护者：前端实施线（Hermes 直营 + Codex 协作）。北极星：简单好用、功能用的全。
> 本文对照 docs/PLAN.md（M5/M6）与 web/src 现状，持续更新。状态标注：✅ 已落地 / 🔜 规划 / ❓ 待裁定。

## 一、后端功能面 → 前端呈现缺口对照

| 后端能力（PLAN/M5/M6） | 前端现状 | 缺口 |
|---|---|---|
| 多网络（一机多网=用户组） | 多凭证切换器（KeyringUI.RoomSwitcher） | ✅ 基本齐；🔜 组内「群组→节点」视图强调层级 |
| join 二键（贴凭证→连接） | AddNetworkModal 表单 | ✅；🔜 凭证粘贴自动识别格式、错误人话化 |
| roster / 上下行速率 / RTT | MinimalistProbeDashboard + DeviceReadings（会话内观测 sparkline） | ✅ 诚实口径已定；🔜 无数据时折叠为一行减负首屏 |
| --network-trunk 多干道 | 干道可视化（图例双轴已双轴化） | ✅ |
| 桌面/移动打包（M6 Wails/gomobile） | SplashOverlay 首启动画 | ✅ Web 层先行；❓ 桌面壳启动画面复用待 M6 |
| 面板按 IP 限速 429 | RetryNotice（Retry-After 解析） | ✅ |

## 二、信息架构（当前）

- 首启：SplashOverlay（仅真正首次访问）→ 空态页（连屿 LOGO + 大「添加网络」按钮 + 设置卡）→ 新手引导三步（可跳过，localStorage 'cm-onboarding-done'）
- 已接入：顶栏（网络切换器/添加/设置）→ 主区（设备卡片、传输、谁连着谁 3D/2D、层级检查器 NestedHierarchyInspector）
- 术语口径（全站强制）：中转节点 / 设备 / 钥匙 / 谁连着谁；技术词放次级

## 三、组件规划（新增按此落位）

- `SplashOverlay.tsx`：首启动画（节点公转/呼吸/波浪省略号）✅
- `KeyringUI.OnboardingRoom`：空态页 + coach marks ✅ 本批
- `NestedHierarchyInspector`：群组→节点层级 ✅ 已有；🔜 中转节点/普通节点身份徽章强化
- 🔜 `WebGLGuard`：WebGL 探测 + 「谁连着谁」2D 降级（评测阻塞项 #1）
- 🔜 代码分割：three.js / 语言词典按需（评测阻塞项 #2，主包目标 <600KB）
- 🔜 focus-visible 焦点环体系（评测阻塞项 #3）
- 🔜 品牌收口：index.html title/meta、i18n 品牌名统一连屿/IsleMesh（评测阻塞项 #4）

## 四、本批范围（已完成）

1. 空态品牌化：CMESH·PANEL → 连屿 LOGO + onboarding.brand
2. coach marks 三步引导（点添加→贴钥匙→看设备），跳过/完成记忆
3. i18n：coach.* 7 键 + onboarding.brand，五语同步

## 五、验收铁律（每批必过）

- tsc --noEmit 0 错 + vite build 通过；i18n 键只增不删、五语同步
- 诚实性文案一字不动；3D 画布渲染逻辑不动（外框层除外）
- /api/mesh 同源铁律不变
