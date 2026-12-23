# Viewer Phone

`viewer.phone` 是独立外部 Viewer 插件，把固定 Android 物理设备接入 Viewer：后端复用 Browser 的 H.264 媒体面，网页通过 **WebRTC** 观看并直接操作手机；Agent 使用独立的语义快照 MCP。设备不能通过 API 新建或删除，也不会被替换成另一台设备。

## 目录

- `backend/`：ADB、固定设备状态、人类/Agent lease、`screenrecord` H.264 发布、语义快照、Viewer RPC 和双 MCP。
- `frontend/`：Phone Dock、WebRTC 视频页、直接触控输入、常用动作按钮和 MCP 设置。
- `plugin.json`：插件 manifest。
- `android-emulator.md`：本机 Android 15 AVD、KVM、ADB 与 systemd 用户服务的固定部署和运行手册。

## 固定设备与视频

- 后端从 `adb devices -l` 发现物理设备，使用 serial 的稳定哈希生成 `dv_` 设备 ID。Dock 只列这些已知设备。
- ADB 中暂时消失的设备保留为离线条目；unauthorized/offline 不接受控制。后端重启不恢复旧 lease。
- 多个 watcher 共用每台设备的一条采集流。最后一名 watcher 离开后停止采集；关闭视频页不会关闭手机、App 或 Agent lease。
- 设备端循环执行 Android 自带 `screenrecord`，每段最长 180 秒后自动续采，输出 Annex-B H.264。无需 scrcpy、FFmpeg、手机端 App 或 Chrome。
- 最长边默认为 720 px，码率默认为 4000 Kbps，可在视频页调整；旋转后根据物理屏幕方向更新采集尺寸和坐标。
- 后端把 access units 发布到 Viewer Gateway `/api/media/publish`；网页使用 `/api/media/ticket` + `/api/media/webrtc` 建立 WebRTC。**控制 MCP 不负责视频，视频也不经过 Bus mailbox。**

## 人工操作

视频页支持：

- 在画面上点按、拖拽滑动和滚轮滚动；坐标按视频实际显示区域归一化后映射到物理屏幕。
- 隐藏键盘输入框，支持常见 Android 按键和组合输入结束后发送文本。
- 返回、主页、最近任务、通知、上/下/左/右滑按钮。
- 单行文本、启动 package、打开 HTTP(S) 链接、电源键。
- 截图保存为本地 PNG 并返回文件路径，避免大图片超过 Bus 单帧上限。
- 复制 `device_id`、显式接管、释放控制、重新采集，以及独立的分辨率/码率控制。

人工输入由 `frontend/src/humanInput.ts` 串行发送，并共享同一次控制申请；首次动作不会在等待 lease 时丢失或乱序。

ADB `input text` 仅提供单行文本输入。Unicode/中文取决于设备输入法实现；本版本不提供完整 IME、剪贴板、多指手势或伴随 App 的注入触摸验证。

## 人类与 Agent 互斥

- `phone_require` 获取或续租 Agent lease；同一有效 lease 续租不会中断正在执行的操作。
- 另一 Agent 获取同一设备时返回 `device_busy`，不等待、不抢占、不改选设备。
- 人类显式 takeover 会撤销 Agent lease、清除快照，并**取消正在执行的 ADB 操作**。旧 Agent 后续调用返回 `human_in_control` 或 `invalid_lease`，不会排队补做。
- 人类 lease 默认 60 秒并随输入续期；Agent lease 默认 10 分钟。释放、离线和插件关闭也会取消对应 Agent 操作。
- `phone_release` / `phone_handoff` 只释放控制，不关闭手机或 App。人工完成后必须重新 require 和 snapshot。
- Agent 快照返回有界可见文本和交互元素；`element_id` 必须搭配原 `snapshot_id`。每次动作后快照失效。
- 密码字段拒绝 Agent 自动输入。密码、验证码、支付和授权由人工完成。
- 本版本不宣称能通过 OS 注入触摸计数区分人类与程序触摸；不要把该插件当作不可绕过的反自动化边界。

## Agent MCP

默认监听 `http://127.0.0.1:18741/mcp`，仅绑定 loopback。提供 15 个工具：

- 状态与 lease：`phone_status`、`phone_require`、`phone_release`、`phone_handoff`。
- 观察：`phone_snapshot`、`phone_screenshot`、`phone_wait`。
- 操作：`phone_tap`、`phone_type`、`phone_swipe`、`phone_key`、`phone_launch`、`phone_open_link`、`phone_notifications`。
- App：`phone_apps`。

除 `phone_status` 外都需要有效 Agent lease。Agent 只能使用用户明确提供的 `device_id`，没有设备枚举、current device 或自动 bind 工具。

`phone_screenshot` 返回真正的 MCP image content，同时把 PNG 保存到本地；结构化结果只保留路径等元数据，不把 base64 再复制进文本。

## Control MCP

默认关闭；启用后监听 `http://127.0.0.1:18742/mcp`，仅绑定 loopback。提供 6 个低层工具：

- `phone_devices`
- `phone_watch` / `phone_unwatch`
- `phone_control`
- `phone_action`
- `phone_screenshot`

该接口与网页共用 watcher、人类 lease 和动作语义，坐标使用 0..1 归一化值。它不包含视频本身；视频仍由 Viewer 网页通过 WebRTC 接收。

两个 MCP 均可在「插件管理 → Phone → 插件设置」独立启停和改端口，配置保存于 `plugins.viewer.phone.mcp`，listener 热切换，不重启设备采集。

Hermes 可按需配置：

```yaml
mcp_servers:
  viewer_phone_agent:
    url: "http://127.0.0.1:18741/mcp"
    timeout: 45
    connect_timeout: 10
    sampling:
      enabled: false
  viewer_phone_control:
    url: "http://127.0.0.1:18742/mcp"
    timeout: 45
    connect_timeout: 10
    sampling:
      enabled: false
```

已有 Agent 进程不会热加载新增 MCP 配置，需重读配置后使用。

## 虚拟机生命周期与 rescue

「插件管理」里停止/停用 `viewer.phone` 只结束后端进程，**不会关闭已启动的 Android 虚拟机**（systemd user unit 独立于插件存活，插件重启后自动接管）。后端不在线时插件前端整体卸载（framework v0.55 rule 3b），设置里的虚拟机「停止」按钮随之不可用——此时管理面板会显示 plugin.json 声明的 rescue 警示与「关闭所有虚拟机」按钮（framework v1.50），等价于手动执行：

```bash
plugins/phone/backend/run --rescue-stop-avds
```

该一次性命令不连总线：停止全部 `viewer-phone-avd-*` 与旧版 `viewer-android-emulator.service` user unit，对 adb 中仍在线的 emulator 补 `emu kill`，最后验证全部清空；30 秒内仍有存活则以非零退出并列出残留。

## 持久化与运行依赖

默认状态文件为 `$XDG_DATA_HOME/viewer/phone-devices.json`，未设置 XDG 时为 `~/.local/share/viewer/phone-devices.json`；截图保存在相邻 `screenshots/`。文件包含固定设备与视频设置，不包含 lease 或快照。

需要：

- Go 与 Node/npm（构建）。
- Android SDK `adb`，以及已启用 USB/无线调试并授权此宿主机的 Android 设备。
- 正在运行的 Viewer Gateway，供媒体发布和 WebRTC 使用。

```bash
cd plugins/phone/frontend
npm ci
npm test
npm run build

cd ../../..
go test -race ./plugins/phone/backend
go build -o /tmp/viewer-phone ./plugins/phone/backend
```

`backend/run` 每次启动都会构建并运行后端。监督模式在 Viewer「插件管理」中注册 `viewer.phone`，启动命令留空；standalone 示例：

```bash
plugins/phone/backend/run \
  --kernel-ws ws://127.0.0.1:8765/ws \
  --gateway-url http://127.0.0.1:18100
```

默认 MCP 健康检查为 `http://127.0.0.1:18741/health`；Control MCP 改为其设置中显示的地址。本机 Android 15 模拟器的部署与维护见 [android-emulator.md](android-emulator.md)。真机画面、延迟、旋转与设备输入法兼容性仍需连接目标 Android 设备验证。
