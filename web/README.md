# cmesh 驾驶舱（cockpit）

3D 名册视图的前端源码。构建产物是**磁盘上的 Web 层**（`web/dist/`），由锚点
`serve-discovery --panel` 伺服在 `/panel`，轻量版在 `/panel-lite`。锚点按
`--web-root` 旗标 → `CMESH_WEB_ROOT` 环境变量 → 可执行文件旁 `web/` 目录的
优先级找到它。

核心二进制零内嵌：`internal/relay` 不允许出现任何 `//go:embed`
（`internal/relay/webroot_test.go` 有守卫测试卡这条）。Web 层缺失不阻断锚点
启动——`/panel` 回 404 JSON，伺服层按请求重读磁盘，补装无需重启。

## 构建

```bash
cd web
npm ci
npm run build          # 产物写到 web/dist：index.html + panel-lite.html + assets/
npm run lint           # tsc --noEmit
```

把锚点的 `--web-root` 指向 `web/dist`（或把 dist 内容放到可执行文件旁的
`web/`）：

```bash
cmesh serve-discovery --addr 0.0.0.0:18090 --announce <公网IP>:18090 \
    --device-passphrase <口令> --panel --web-root /路径/container-mesh/web/dist
```

## 开发

```bash
CMESH_ANCHOR=http://127.0.0.1:18090 npm run dev   # vite，默认 5173
```

开发服务器需要一份 `/api/mesh` 的数据才能渲染名册：`CMESH_ANCHOR` 指向一个
真实锚点，vite 把 `/api/mesh` 代理过去，页面弹出的令牌框里填面板令牌。
不连锚点：页面显示「未拿到名册」，不会编造设备——这是刻意的，
驾驶舱显示的每一个数字都必须来自真实数据。

## 约束

- **零外部引用**：不许引 CDN、web font、外部图片。面板要在没有外网的容器里渲染。
  守卫测试在 `internal/relay/cockpit_test.go`，审计对象是**构建产物**
  （`web/dist`；未构建时这些测试显式 skip 并在输出里指路）。
- **不编造**：地理、运行时指标 cmesh 不采集，就写「未登记」「未采集」。
  不许用演示数据填充（`TestCockpitHasNoDemoControls`）。
- 令牌只走 `X-Panel-Token` 请求头，不落 URL。
