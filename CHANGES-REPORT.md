
## 迭代跟进（2026-12-15，Codex gpt-6.3-astra 执行 · Hermes 补收尾）
- RESEARCH-REPORT.md：上游 15 笔（8c383ce..10ad463）逐笔分析 + 优化建议（429 分层、角色/状态双轴、拨号预算不可当死亡阈值等）。
- web/src/data/panelRequest.ts（新增）：面板请求统一走预算感知通道——429 + Retry-After 解析、失败凭证 10/min 与正常 240/min 区分、跨域读不到头时的回退等待。
- RetryNotice.tsx（新增）+ i18n 双语 16 键：限流横幅「请求过于频繁，X 秒后自动重试」「凭证验证失败次数过多，请核对凭证」，探测忙碌 429 只延后探测不打断名册刷新。
- MemberStatus.tsx（新增）：图例双轴对齐上游 b87fbe9 语义——形状=角色（方形锚点/圆形成员）、颜色=心跳状态（绿在线/灰离线）；「无端点」不再暗示离线。
- IsometricMeshCockpit：移除画进地球底图的静态状态色层（心跳变化不再重绘纹理），状态由实时标签+节点环呈现。
- 质量门：tsc 0 错、vite build 过。CHANGES-REPORT 由 Hermes 代为收尾（Codex 会话时限打断）。
