# Viewer Plugin Framework 设计文档

> 状态：**草案 v1.51**（2026-12-23）。本文档是架构决策的唯一权威来源，逐节评审、迭代定稿。只记录已决定的内容，不记录决策过程。**线路级协议规范见 `docs/plugin-protocol.md`。**
> v1.51 变更：**Claude Code 接入为第五个 headless agent 插件**——新增 `viewer.agent-claude`（Go `internal/plugins/agentclaude`），经 ACP 适配器 `@agentclientprotocol/claude-agent-acp`（Claude Agent SDK）复用既有 ACP 租户契约：`start`/`prompt`/`cancel`/`catalog-refresh` RPC、`event`/`turn-ended` 帧与 retained `catalog` 邮箱不变，`VIEWER_CLAUDE_COMMAND`/`VIEWER_CLAUDE_ARGS` 控制启动（默认 `claude-agent-acp`）；适配器继承守护进程环境（`~/.claude/settings.json` 供端点/密钥/模型，`CLAUDE_CODE_EXECUTABLE` 可指定本地 `claude` 二进制）。模型维度与 opencode 同形（select 型 `model` config option 发现 + `session/set_config_option` 强制），但取值为裸别名/ID 无 provider 维度，统一归入 `default` provider；非 default provider 直接拒绝 start。`session/load` 的历史回放更新在回调安装前到达，天然丢弃。chat 默认 agents 映射新增 `claude → viewer.agent-claude`；黑盒覆盖 `scripts/mock_claude_agent.py`（确定性 smoke_chat）与 `scripts/smoke_claude_live.py`（真实端点 opt-in，不计入 smoke_all）。
> v1.50 变更：**插件声明式 rescue 清理命令**——插件包的 `plugin.json` 可携带可选 `rescue {label, hint, command}` 块，描述一条一次性清理命令，用于回收比后端进程长寿的资源（虚拟机、守护进程等）。supervisor 新增 `supervisor:_:rescue {id}`：仅当插件进程不在运行时执行声明的 argv（相对路径相对插件目录解析，**不追加** `--kernel-ws`，90s 超时，输出截断 32 KiB 回传），core 不含任何插件专有语义。`supervisor:_:list` 载荷附带校验过的 rescue 块；插件管理面板在插件未运行且有声明时显示 hint 警示与一键清理按钮及执行结果。viewer.phone 以此提供「关闭所有虚拟机」（`backend/run --rescue-stop-avds`：停止全部 viewer-phone-avd-* 与旧版 viewer-android-emulator user unit、adb emu kill 残留 emulator 并验证清空），修复「停用插件后 AVD 仍在后台占用 CPU 且无从关机」的缺口。
> v1.49 变更：**文件管理器每次打开独立预览**——文件选择不再更新或聚焦管理器配对的 `viewerId`，而是始终创建独立 `file-viewer` 实例并在新 Pane 打开；管理器只持久化 `{dir,showHidden}`。每个预览可独立 pin，多个固定文件同时显示在 Sidebar。
> v1.48 变更：**Chat 消息正文直接使用内容字号**——移除 TurnContent 对内容基准额外叠加的正文 ×4/5 紧凑系数；Settings 的内容字号就是聊天消息与共享 Decision 来源消息的实际正文字号，UI 字号仍只控制界面与控件。标题、代码及细节钉值规则不变。
> v1.47 变更：**排队普通消息在出队时补齐 Decision 关联**——消息入队后、上一轮结束时新生成的 pending Decision，会在该消息实际出队执行前由这条普通回复 resolved，并记录其 dispatch；入队时已关联的不重复处理，队列顺序与 Auto Route 不变。
> v1.46 变更：**Agent 本地文件链接**——非 Raw Turn 的统一 Viewer post-prompt 要求以 `viewer-file:///绝对路径` Markdown 链接呈现本地文件；共享 TurnContent 拦截该 scheme 并经 Shell 打开 file-viewer，其他网页链接与 Raw 注入边界不变。
> v1.45 变更：**Task 普通打开直接定位最新消息**——打开或切换 Task 时清除上一 Task 时间线，请求最新历史页并直接置底，不再保存或恢复普通滚动锚点；只有 Decision 来源跳转使用一次性锚点。
> v1.44 变更：**Metrics 来源归属与 Hermes 采集补齐**——保留 ACP prompt 响应 usage，Hermes 按会话进程累计差值记账；聚合保留执行时来源与跨日期 Turn 归属，前端新增来源覆盖、热力图详情/指标切换/日期筛选、交互曲线和 CSV。
> v1.43 变更：**Metrics 双账本与真实 Token 采集**——Agent 每次模型响应的 usage 持久化到 Chat 的 `agent_token_usages`，Viewer 自身 RPC/HTTP LLM 调用及 fallback attempts 独立写入 `llm.sqlite3`；两套账不相加，缓存/reasoning 只作子集，ACP 上下文占用不算消耗。新增 Chat/LLM 聚合 RPC 和 Metrics 前端，提供筛选、趋势、热力图与 Top 10。
> v1.42 变更：**来源 Turn 的后台进程计数与详情**——Hermes 仍是唯一声明后台进程 RPC 的 Agent；Chat 将存活进程列表绑定到来源 Turn，并在历史快照和实时事件中携带同一身份。Agent 消息标题行显示紧凑后台数量，点击打开浮层查看命令、PID 与进程会话 ID；部分进程退出时实时更新，全部结束后只移除对应 Turn 的指示。
> v1.41 变更：**Browser Page 关闭 pane 后保留 Dock 恢复入口**——Browser Dock 列出后端状态中的所有已打开 Page，不再按 active watcher 过滤。关闭最后一个 pane 只停止观看与视频流，Page 条目仍保留，点击即可重新打开；只有显式关闭 Page 才移除条目。
> v1.40 变更：**新 pending Decision 取代同 Task 旧 pending**——Turn 结束持久化新的 pending Decision 时，在同一事务中取消同 Task 全部其他 pending Decision，保留 `dispatching`、历史状态和其他 Task 不变。后台任务完成唤醒等连续 Turn 因此不再累积可回复 Decision，被取消项仍保留在历史中。
> v1.39 变更：**Browser 前端资产与 plain HTTP 初始化修复**——Gateway 资产相对路径允许首字符为 `_`，接受 Vite 生成的共享 chunk，避免整包上传失败后 Dock 缺少插件入口。TS SDK 公开 `uuidv4()`，Browser pane 改用该安全/非安全上下文均可用的 UUID 助手，避免局域网 HTTP 下组件初始化空白。
> v1.38 变更：**Dock 额度节奏与供应商配额 RPC**——`llm:_:usage` 按 Kimi profile 读取 Coding Plan 5 小时/7 天窗口，`viewer.agent-codex:_:usage` 经 App Server `account/rateLimits/read` 返回同一配额结构，浏览器不接触凭据。Dock 展开时在底部操作区上方显示周余量、已用额度条与时间进度刻度，5 小时用尽优先提示；详情提供短窗口、准确重置时间、手动刷新和 Kimi active/固定账号选择，无可靠周期边界时不绘制时间进度。
> v1.37 变更：**计划重启改为空闲后构建**——`POST /api/admin/schedule-restart` 只武装等待，不再立即构建；watchdog 检测到无 running Chat Turn、无活动 voice relay 后才运行 release build，成功直接优雅重启。这样构建包含等待期间 Agent 对 Viewer 自身完成的修改；构建失败仍落 `failed`，等待及构建中均可取消。
> v1.36 变更：**Decision Center 来源与摘要阅读顺序**——待处理条目按 Chat/Task 来源行 → 普通字重摘要 → 可折叠来源消息 → 回复选项排列；摘要不再作为加粗标题，来源消息与回复控件纳入同一左侧竖线，历史摘要同步取消加粗。
> v1.35 变更：**每轮 Decision 兜底与任务化标题**——非取消 Turn 未输出 marker 时，Chat 自动持久化以 Task 精炼标题为摘要、仅含内置结束动作的 pending Decision；没有 assistant 消息时以来源 dispatch 的用户消息定位。post-prompt 将 `question` 定义为任务特定的本轮内容摘要，禁止通用问句，空标题在前端回退为 Task 标题。非法 marker 仍保留 invalid 诊断，取消 Turn 不生成 Decision。
> v1.34 变更：**紧凑 Task 摘要与最近任务上下文收口**——Turn、rolling Task 和 final Task Summary 统一只描述已完成工作及结果状态，prompt 要求 400 字符内、一个短段落或最多三条 bullet，不再生成未决问题、建议下一步、验证命令或结果、提交/重启状态或建议等交接信息。fresh Context 的跨 Task 层只从同 Chat 最近 5 个 ended Tasks 的 completed final summaries 中选取，默认总正文预算降为 3000 字符，避免短摘要导致更多旧任务回填。
> v1.33 变更：**Decision 阅读顺序与内置结束选项**——Decision Center 的 pending 条目按“来源 Turn 消息 → Decision 控件”排列，正文完整展开并由列表统一滚动，不再使用内部 max-height。Chat 对缺少 `end_current_task` 的有效 Decision 自动追加「结束当前 Task」受控选项，Agent 已提供时不重复；既有 pending Decision 在读取与回复时也获得同一内置动作。
> v1.32 变更：**Chat 分组计数改为紧凑彩色数字**——分组右侧不再显示 running/idle 状态文字和分隔符，只显示纯数字；running 数字使用绿色，idle 数字使用普通文字颜色，并保留各自的状态说明 tooltip。`DockInstanceGroup.meta` 相应声明带语义色调的摘要分段，shell 继续统一渲染。
> v1.31 变更：**Decision 回复统一走 Auto Route dispatch**——Decision 不再继承来源 Turn 的 Role、Provider session 或 `continue_turn_id`；专用回复与自动关联的普通回复都只保留 Decision 生命周期关联，并与普通发送一样异步调用 LLM 重新选择 Role。选中同一 Role 时仍按其 Task/RoleSession 正常复用会话，选中其他 Role 时通过 Task 上下文接续。`end_current_task` 内置控制动作仍不新增 dispatch/Turn。
> v1.30 变更：**Decision Center 紧凑历史、Turn 正文合并与分页查询优化**——resolved/cancelled/invalid 条目默认显示单行，展开后再懒加载来源 Turn；连续 assistant 消息在隐藏各自 Decision marker 后合并为一个 Agent 正文。pending/history 改为有界的上一页/下一页游标分页；独立 `decisions` 表增加 status+created_at+id 索引，并批量读取当前页 Task 标题，避免逐条查库和扫描消息历史。
> v1.29 变更：**Chat 发送接单与 Auto Route 解耦**——`send-message` 先保存并发布用户消息、写入 `routing` OperationReceipt 后即时返回，LLM 路由由按 Task 串行的后台 worker 执行，再推进为 `running`/`queued` 或 `failed`。路由失败持久化可见 error block，重启恢复被中断的 routing 回执。`plugins.viewer-chat.dispatch_router` 独立指定路由模型、超时与 `extra_body`，默认 `k2.8 + reasoning_effort:none + temperature:0.6`。
> v1.28 变更：**Chat 分组运行计数与 Dock 行样式统一**——`DockInstanceGroup` 可提供响应式 `meta`，shell 在分组右侧渲染该摘要，未提供时仍显示实例总数。Chat 按各 open Task 自身 `running` 标志显示 `N running · M idle`；分组行的图标尺寸、字体、行高和间距与 Decision、固定文件入口等普通 Dock 行一致。
> v1.27 变更：**Pi 原生 RPC Agent 接入**——新增 `agentdriver → viewer.agent-pi → Pi JSONL RPC` 驱动，不经过 ACP。RoleSession 保存 `sessionFile`，Turn 以 `agent_settled` 为最终结束；全部 Pi 原始帧进入现有 `raw_json + block + turn_id + seq` 数据面，正文/推理/工具/命令/错误/上下文用量按现有 block 契约归一化。扩展 UI 请求自动取消，写/编辑工具不伪造 `file_change`，其他未映射语义保留为 `other`。
> v1.26 变更：**浏览器本地恢复 Sidebar 与 Pane 工作区**——`viewer.layout.workspace.v1` 保存平铺分割树、Pane 实例身份、活动 Pane 与浮动几何，在插件激活前恢复，变更防抖写入并在 `pagehide` 补写；损坏快照回退为空工作区。Dock 固定展开/宽度沿用现有本地设置，Chat 分组展开集合新增 `viewer.dock.expandedGroups.v1`；hover/menu 保持瞬态，全部 UI 快照不同步后端或其他浏览器。
> v1.25 变更：**清理退役 Chat 路径并同步现行契约**——移除 `parallel_dispatch`、匿名/lane runtime 与一次性 coalesce 迁移工具；ACP/Codex 共用 JSON payload helper。`new_each_run` 始终 fresh，显式来源 Turn continuation 优先；Turn `started` 在 running snapshot 可见后发布，Chat 插件按 generation 丢弃过期刷新，Tasks 页订阅 Turn/background 事件对账。文档同步 ended Task 显式续聊、loopback core transport、`no_route` 和 asset 业务上限。
> v1.24 变更：**移除一次性迁移与修复工具**——删除 Chat-level 离线迁移命令、实现、测试及历史 Python 迁移脚本；Task-first 只维护当前 GORM schema，正常运行时不读取旧 Branch/DAG 数据库。
> v1.23 变更：**Chat 手动持久化排序**——`Chat.position` 取代 pin/updated_at 动态排序；聊天设置的 Chat 列表提供上下移动，`chats:reorder` 事务性保存完整顺序，Sidebar 的可见 Chat 分组严格跟随。pin 只控制空分组常驻，不再影响位置；新建 Chat 总是追加到末尾。
> v1.22 变更：**Pinned Chat 分组常驻 Dock**——Chat 管理中的 pin 决定该 Chat 是否在没有 open Task 时仍保留弱分组；空分组显示 `0` 并保留「＋」直接新建 Task。未 pin Chat 仍只在其有 open Task 时出现，最后一个 open Task 结束后移除；ended Task 本身不进入 Dock。`DockProvider.groups` 支持插件声明可保留的空弱分组。
> v1.21 变更：**Dock 实例表现与行为归插件**——`DockInstance` 统一声明 icon/label，并可提供 `open`、右侧响应式 `meta` 与 `actions`；shell 只负责统一渲染，移除 `provider.remove` 特判。显式列入 `instances` 的 singleton 固定显示，Decision Center 从 Dock-foot 全局 action 迁入普通实例列表；Chat/group 改用对话图标。
> v1.20 变更：**独立 Decision Center 与来源 Turn 上下文**——全局 Center 拆为独立前端插件，通过 Chat RPC/event 工作，不直接读 DB；单列表 pending 优先、历史置后并按状态着色，不显示 Turn 完成记录。每个 Decision 可展开来源 Turn 的 user/assistant 可见消息，复用 Chat `TurnContent`，以 `showActivities=false` 排除 tool/reasoning 等活动块。
> v1.19 变更：**Decision 排除行内代码标签**——检测与解析统一忽略 Markdown inline code span 中的 Decision 开闭标签，避免协议说明被误判为未闭合 marker；非代码的行内 opening、真实未闭合 marker 及其他核心语法错误仍保持 invalid。
> v1.18 变更：**Decision 每轮提示、受控结束动作与 Role 活动高水位**——Decision post-prompt 独立于 Role prompt，fresh/resumed/bridge 均在完整用户 prompt 末尾追加一次，raw 不注入；`option_action: end_current_task` 通过原 Decision option 身份直接结束 Task，不新增 Turn。bridge 以已结束 Turn 的 `ended_at` 为高水位，不再把同一 Role 上一轮输出当作 missed work。
> v1.17 变更：**主题配色收敛与 Task 运行状态归属**——外观设置只保留 4 个基色和 1 个代码颜色，所有语法 token 由代码颜色与文字色派生，移除高级颜色定制界面及暗色固定语法色板；Preview 使用真实 hljs token。Dock 的 running 只读取各 Task 自身的后端标志，Turn/background 事件刷新 Task 元数据，禁止 Chat 级 running 回退。当前 Task 的 stop 通过 Turn ID 注册到 pane chrome；移除 Markdown/JSON 导出按钮与 Turn 内容 max-width。
> v1.16 变更：**支持局域网 plain HTTP 的组件初始化**——统一 `utils/randomUUID.ts`：安全上下文使用原生 `crypto.randomUUID()`，非安全上下文通过 `getRandomValues`（或最终随机回退）生成 RFC 4122 UUID。Composer、文件实例、文件 watch 和 LLM 配置不得在组件初始化时直接调用仅安全上下文可用的 API；否则 localhost 正常而局域网访问时子组件会空白。
> v1.15 变更：**修复独立预览的构建/重启与 composer 布局边界**——release build 支持 `VIEWER_REPO_ROOT` 并显式更新当前运行二进制；首页以 `X-Viewer-Process` 标识后端代际，普通重启只在替换进程响应后刷新。composer 移出消息滚动/裁切容器，作为 Task 根布局的独立底部 footer。
> v1.14 变更：**Chat 分组默认全部折叠**——移除分组左侧 chevron，点击 Chat 名称本身切换展开/折叠；展开状态仅保留在当前页面会话，刷新后恢复全部折叠。
> v1.13 变更：**压缩 Dock 纵向密度，ended Task 保留输入框并支持显式续聊**——分组和 Task 行使用紧凑行高、取消额外条目间距。ended Task 页面始终显示 composer，用户发送普通消息时携带 `reopen_ended=true`，后端将 Task 恢复为 open 后继续同一次 dispatch；既有 final summary 保留为历史上下文但取消 final 标记。未显式续聊的 programmatic dispatch、decision 和其他写操作仍遵守 ended 边界。
> v1.12 变更：**Dock 改为 Task-first 分组导航**——全部 open Tasks 进入 Dock，Chat 仅作为弱化、可折叠的分组标题，不再重复出现在 Task 条目名称中；组内 running 优先，分组首行提供直接新建并打开 Task 的入口。导航只分页读取 Task 元数据，不加载消息历史。open Task 的消息 composer 固定为独立底部 footer，ended Task 仍只读。
> v1.11 变更：**Chat Task-first 重构**——以 `Chat → Tasks → Turns/RoleSessions/Messages` 取代 Branch/DAG/lane；Task 可 ended 且不可重开，RoleSession 和队列按 Role×Task 隔离。Decision 使用完全平铺 `<viewer-decision>` key-value 协议，回复经普通 dispatch 续接原 Role session。fresh Context 由 ended Task final summaries、当前 Task Turn Summaries、最近 ended Turns 原文及 Chat 级 Hindsight 构成；Task Summary 按精确 `source_turn_ids` 滚动。前端每视图只显示一个 Active Task，独立 `chat-tasks` 页面承担跨 Chat 管理，Dock 仅显示 pinned/running/各视图 current open Tasks。Branch/Loop 插件、RPC、表、页面和缓存不保留兼容层。
> v1.10 变更：**大目录分页与目录大小订阅修复**——`file:_:list` 一律分页，默认 100 项、上限 200，返回 `{offset,limit,next_offset,has_more}`；后端按目录流分批读取，`dirs_only` 和隐藏项过滤后再计算 offset，仅对当前页逐项 stat，不再全量 `os.ReadDir` 或生成无界 bus 响应。文件列表滚动到底自动取下一页并保留手动重试，目录树按节点显示“加载更多子目录”；树与列表之间增加可拖拽/键盘调整的分隔条。目录大小是跨实例长生命周期订阅，必须使用全局 shell bus 并等待订阅完成后再 enqueue，不能经过会在 pane 关闭时退订、且 fire-and-forget 的 `ctx.bus.subscribe`。
> v1.09 变更：**跨实例上传队列与进度面板**——文件/目录任务、目录扫描和顺序 worker 属于浏览器 Tab 内的 file-manager 模块单例，不再属于某个 pane；关闭或重开 File Manager 不丢失任务状态，多个实例显示同一队列。标题栏云上传按钮切换浮动面板，显示总体与逐文件字节进度、当前文件平均速度和 ETA；XHR upload progress 提供真实字节数。关闭浮动面板只隐藏 UI，不取消上传；清除操作只移除已结束记录。目标目录仍在入队时固定，完成事件通知所有打开到受影响目录的实例刷新。
> v1.08 变更：**文件夹拖放上传**——通过 `webkitGetAsEntry()` 同步捕获拖放条目，递归分批读取目录并重建相对路径；目录任务先于其子项进入同一顺序队列，空目录也会创建。已存在目录合并使用，文件冲突仍按既有规则确认覆盖；扫描期间固定目标根目录。浏览器 API 不暴露软链接身份与 target，本功能只上传浏览器提供的普通文件和目录，不承诺保留软链接。
> v1.07 变更：**文件管理器目录树、动态大小与管理操作**——①`file:_:list` 增加可选 `dirs_only`，管理器显示可收起的懒加载目录树，仅展开时取子目录，进入深层路径时逐级展开祖先，不跟随目录 symlink。②`file:_:du` 改为单 worker 串行队列并立即返回 queued/running；每批最多 128 个目录项、批次间隔 2ms，约 100ms 经 `file:_:du:progress` 发布部分/最终结果，`file:_:du:cancel` 可取消；可见目录自动排队，同路径任务去重。③新增 `file:_:mkdir {dir,name}` 与 `file:_:delete {path}`，目录删除递归执行、根目录拒绝删除、symlink 仅删链接本身；管理器提供新建/删除操作并在变更后失效对应树分支。④文件选择与多文件拖放共用同一顺序上传队列，目标目录在入队时固定，沿用既有覆盖确认与原始字节 ticket 数据面。
> v1.06 变更：**文件管理器与文件预览器拆分 + 目录大小与原始流上传**——①独立 `file-manager` / `file-viewer` 多实例，分别持久化 `{dir,viewerId}` 与 `{path,mode,trim…}`；管理器默认更新并聚焦配对预览器，显式动作才新建面板，未固定实例清理同时统计平铺和浮动面板。②`file:_:du {path}` 提供按需可取消、不跟随 directory symlink 的递归统计，返回 size/files/directories/errors/complete；浅层目录列表不自动递归。③`file:_:upload:ticket {dir,name,overwrite}` 签发绑定绝对目标与覆盖策略的独立短效票据，`POST /api/files/upload?ticket=` 直接流式上传原始字节；同目录临时文件完成后原子发布，无覆盖通过 `renameat2(RENAME_NOREPLACE)` 防最终竞态，冲突返回 409，UI 仅在用户确认后申请 overwrite=true 票据。
> v1.05 变更：**进一步收敛标题字号**——H1/H2 默认派生系数由 ×6/5、11/10 调整为 ×11/10、21/20（即 1.1×、1.05×）；默认内容字号 15px 时为 16.5/15.75px，H3/H4 与 700 字重不变，细节定制钉值仍优先生效。
> v1.04 变更：**前端诊断日志经共用总线进入后端日志**——shell 通用 helper 以普通 publish 发送 `frontend:_:log {level,component,message,context,ts}`（level 仅 debug/info/warn/error，ts 为浏览器毫秒时间戳），fire-and-forget 且断线失败不影响原操作；新 core plugin `frontend-log` 订阅该事件并按后端 `slog` JSON 格式写入 `viewerd.log`，保留原 message/context 并补充 `source=frontend`、component、客户端时间与 browser origin。chat dispatch 的非成员角色过滤 warning 同时保留浏览器 Console 副本和此后端副本。
> v1.03 变更：**分支后台运行指示补齐**——`chats:list`（带 chat_id）新增 `background_branch_ids` 快照；`chat:_:background` 的 active/inactive 帧均携带 `branch_id`。分支 tab spinner 与 merge/archive busy guard 统一合并普通 running turn 和 post-turn background hold，pane 刷新后可恢复；running turn 直接消费自身 `branch_id`，不再依赖可能尚未建立的 session 映射。
> v1.02 变更：**弱化标题字号层级**——H1–H4 默认系数从 ×28/15、23/15、19/15、16/15 调整为 ×6/5、11/10、1、14/15；默认内容字号下为 18/16.5/15/14px，保留 700 字重。聊天紧凑正文不再二次缩小标题，细节定制钉值仍优先生效。
> v1.01 变更：**Dock 去常驻工具入口 + 聊天管理并入聊天设置**——①singleton 工具不再自动生成 Dock 项；文件、Bus Inspector、插件管理和终端只从「＋」打开，`create()` 返回实例 id 时 shell 直接打开新 pane。②Dock 只列置顶聊天、置顶文件和有 watcher 的已打开 Browser Page；未置顶聊天/文件及运行中终端不占位。③聊天管理独立插件删除，聊天/Roles/路由完整迁入聊天插件 `settings`，共享 MasterDetail 移至 shell。
> v1.00 变更：**统一插件目录与插件自有设置**——①前端 `definePlugin` 新增 `name` 与可选 `settings` 组件；静态和外部 loader 均注册插件目录及设置，热卸载同步移除。②「插件管理」合并显示内置插件（默认启用、无外部进程控制）与 supervisor 外部插件，并在运行状态下方以独立 `<plugin>:settings` ctx 动态挂载设置组件；语言模型、语音控制迁入此处并移除独立 Dock 面板，语音耳机操作按钮保留。③Browser MCP 配置 `plugins.viewer.browser.mcp {enabled,port}` 默认启用 18732，插件设置可热启停/换 loopback listener，不重启 Chrome 或视频流。
> v0.99 变更：**chat 实时帧 branch 归属与消息时间**——①筛选视图中未知 turn 归属的实时 message/block 先暂存，不得 fail-open 进入所有 branch；turn feed 或历史 seed 补齐后仅接纳当前线的暂存帧，丢弃其他线帧，并清除窗口/session cache 中该 turn 的误入项。`target` 等不带 `branch_id` 的 phase 不覆盖已有归属；「全部」视图不做归属延迟。②消息时间当天只显示时分，更早显示日期+时间，按浏览器本地自然日判断。
> v0.98 变更：**InputSession 发送意图与 queue/draft 生命周期**——①InputSession 持久化 `branchId + mode + queuedDispatchId + revision`，语音等待前冻结文本、目标线、角色和一次性选项；面板关闭后的插件 sender 仍发原 branch/raw，queued-edit 仍调用 `queued-update`。发送完成只清同一目标且未再编辑的快照。②queued-edit 与普通 per-line 草稿分层，进入编辑保存普通草稿并暂停 draft sync，取消/成功恢复，切线不得把排队文本 flush 成普通草稿；条目已消失时保留编辑文本为原线普通草稿。③`draft:get/set` 校验 chat 与活跃 branch，旧响应须通过 line+generation+revision 守卫；删除 branch/chat 清理 Draft，源线有非空草稿时拒绝 merge/archive，前端合并前 flush 当前及切线待写草稿。④`queue_full` 等拒绝路径不得修改 `lineRaw`。
> v0.97 变更：**chat branch 数据归属与视图瞬态隔离**——①`continue_turn_id` 同时继承源 turn 的 role、session 与存活工作线；新 turn、busy/queue、草稿清理和 History DAG 均落在该线，已合并内容沿 merge 链续到目标线，legacy archive-only 线仍只读。②自动角色路由的 recent history 改从目标线的 DAG 成员集合读取，不再读取整 chat 最近消息；turn summary 的 user query 通过 `turn.dispatch_id` 关联本批次输入，禁止跨线按时间猜测。③branch tab 切换丢弃旧视图尚未 flush 的 message/block 缓冲（随后由服务端 delta 补齐）并退出 queued-edit；optimistic 用户发送绑定目标 branch 集合，等待回复绑定 `dispatch × role × branch`，真实回声按同一归属对账，同 role 的其他 branch 不再串显或误清除。
> v0.96 变更：**异步生命周期与可靠性收口**——①supervisor 完整保留 registry 中的 disabled 条目，管理写事务串行化并在持久化失败时回滚内存；start/restart/delete 经 per-plugin 操作锁排序，删除后排队中的 start 不得复活进程；连续崩溃计数只由稳定运行窗口或手动启动重置。②外部前端 loader 的失败 hash 由定时器在 30s 后自动重试；`activate()` 纳入加载生命周期，异步失败回滚全部注册项并进入同一重试路径。资产分片在会话锁内累计，32 MiB 单文件与 64 MiB 总量上限按最终大小生效。③chat 所有分页/增量续接使用 view generation 防止旧 RPC 回写，三页增量仍未到 live edge 时强制最新页重载；detached 上界随缓存保存但重开时强制刷新。files 的 PDF 同实例刷新并回收 superseded Blob URL，TeX/Notebook 补齐异步取消与卸载清理；共享 `fileData.ts` 统一文件 RPC/data plane。

> v0.95 变更：**文件下载**——`/api/files/raw` 新增 `?download=1` 参数：gateway 回 `Content-Disposition: attachment; filename*=UTF-8''<PathEscape(base)>`，字节仍走 ServeContent 流式（不经前端内存，无大小上限）；files 面板 chrome 在有打开文件时新增下载按钮（`bi-download`，紧随刷新按钮）：取 ticket → URL 拼 `&download=1` → `<a download>` 点击，浏览器原生保存对话框。

> v0.94 变更：**ipynb ANSI 完整渲染**——notebook 文本输出（stream/error traceback/text-plain/JSON）不再剥 ANSI，改经 `plugins/files/ansi.ts` 完整渲染为 span：SGR 16 色/256 色/真彩 + bold/dim/italic/underline/strikethrough/inverse，`\r` 真终端行覆盖语义（tqdm 进度条塌缩为终态）、`\b` 退格、CSI K 行擦除，其余转义（光标移动/OSC）丢弃；逐字符样式缓冲 + 同行同 CSS 合并 span；文本全部 HTML 转义，v-html 安全；调色板用 xterm 固定值（深色主题下黑色不可见为已知取舍，同 Jupyter）。截断先作用于原始文本再渲染，未闭合 SGR 容忍。

> v0.93 变更：**ipynb 预览（纯前端）**——files 插件新增 `.ipynb` kind（`NotebookPreview.vue` + 纯解析模块 `notebookModel.ts`）：notebook JSON 走 `file:_:ticket` → `/api/files/raw` 数据面获取（绕过 bus read 1 MiB 上限，内嵌输出的真实 notebook 常超限），render/source 切换同 latex；markdown cell 走共享 markdown 管线（KaTeX/mermaid），code cell hljs 高亮 + 行号 + `execution_count` gutter；输出渲染：stream 文本（stderr 染色）、base64 栅格图、SVG 包 data-URL `<img>`（脚本不执行）、`text/html` 沙箱 iframe（无 JS，交互式输出只见静态回退）、JSON pretty-print、error traceback 剥 ANSI；单输出文本 cap 64K + 截断提示；同路径 reload 保持挂载并恢复滚动偏移（TexPreview 同款契约）。零后端改动。

> v0.92 变更：**Raw 发送模式（composer 隐身开关）**——composer 在 ⚡ 旁新增持久 raw 开关（`bi-incognito`），状态浏览器本地按 chat+branch 记忆（`viewer.chatRaw.v1`，键 `chatId:branchId`，切分支 tab 即切状态）。raw 发送带 `raw: true`：prompt = @引用段 + 消息本体，跳过 workspace/chat 公共 prompt、role prompt、line context（summaries+tail+recall）与 "while you were away" 桥；session 语义完全不变（该 resume 就 resume——像直接用 CLI 驱动 agent，viewer 只显示）。写侧照常（turn summary、Hindsight retain 不关门），关掉 raw 后新 session 立即恢复完整注入。raw 标志随排队消息携带；后台任务完成的合成续跑继承该线路最后一次 dispatch 的 raw 状态（内存 `lineRaw`，重启归零=正常模式）。想开纯原生环境：新开 branch + 开 raw（branch 首条 turn 本来就是 fresh ephemeral session）。已有 session 里早先注入的 context 仍在 agent 侧——raw 只控制「这次发送注入什么」。workspace-bar 发送无分支选择，跟随主线 raw 状态。

> v0.91 变更：**LaTeX 预览滚动保持**——①`FilePreview` 同路径重载（watch 事件/手动刷新）不再卸载旧渲染：`load(preserveScroll)` 在内容已在屏时保持 status/text 不动、后台取新内容（原来 status→loading 会卸载 TexPreview，异步重渲后任何 scrollTop 恢复都不可能生效）；内容未变则完全不触发重渲。②`TexPreview` 重渲锚点：同文件重渲前捕获视口顶部最深处元素（标签+文本键+子索引路径+px 偏移），v-html 替换后恢复——文本键优先（上方插入内容导致兄弟索引漂移时仍精确），索引路径兜底，比例最后；图片改写完成后再恢复一次，未加载完的 img load 时继续重锚，`document.fonts` 仍在 loading 时 MathML 字体落地后再重锚一次（首次编辑时公式高度会随字体落地变化）；用户手动滚动即锁定本轮不再重锚。切换文件不锚定（新文件从顶部开始）。无后端改动。

> v0.90 变更：**LaTeX 预览出版类前置元数据适配 + PDF 图内联 + 引用悬停**——①`TexPreview.vue` 新增前置预处理 `normalizeFrontmatter`（主源与 `\input` 伴随文件同套）：剥离 `\title[short]`/`\author[marks]` 可选参数（引擎会把标题渲成 `[`、作者正文丢失）、`\affil[n]{…}`→`\thanks{…}`、sn-jnl 命令式 `\abstract{…}`→环境式、删除 `\FloatBarrier`、解开 `\fnm/\sur/\orgdiv/\orgname/\orgaddress/\city/\postcode/\country` 等单参数命令（内层优先迭代）；替换不改行数，引擎警告行号保持准确。真实 sn-jnl 论文（9 作者 7 单位）验证：46 警告→0。②PDF 格式 `\includegraphics` 不再降级为链接片——经 `file:_:pdfpage`（page 1、scale 2、trim 0 全页）取 WebP 栅格转 blob URL 内联显示，复用 PdfPreview 的服务端管线与缓存；blob 随重渲/卸载回收。EPS 等其他不可显示格式仍为链接片。③引用悬停：悬停 `\cite` 链接（`#bib-KEY`）显示对应文献 `<dd>` 全文的浮动 tooltip（fixed 定位、viewport 右缘钳制、pointer-events 无），不跳转即可核对条目。④标题块顺序修正：前置元数据写在 `\maketitle` 前的类（sn-jnl）导致引擎把摘要排在标题前，渲染后 DOM 重排 titleblock→abstract。代价说明：作者↔单位的上标编号随 `\author[marks]` 剥离丢失（单位列表仍完整按序列出）。无后端改动。

> v0.89 变更：**LaTeX 文件预览（纯前端）**——files 插件新增 `.tex` 预览 kind（`TexPreview.vue`，带 render/source 切换）：浏览器端用 faster-latex WASM 引擎（`@arena.ai/faster-latex`，Apache-2.0，懒加载独立 chunk ~800KB 不进主包）把整篇 LaTeX 渲染为 HTML——章节编号、目录、figure/table + `\caption` 编号、公式编号、`\label/\ref/\eqref` 交叉引用、natbib 引用与 `.bib` 文献表、`\newcommand/\newenvironment` 运行时宏；**公式输出 MathML Core 由浏览器原生渲染**，字体/颜色跟随 CSS 而非烘焙样式。伴随文件（`\input/\include` 源、`\bibliography` 的 .bib）经 `file:_:read` 读入，以源码中书写的项目相对路径为键组成虚拟文件映射交给引擎（缺失文件引擎只警告不失败）；`\includegraphics` 相对目标渲染后改写为 §6.2 ticket URL（`file:_:ticket`），`<img>` 无法展示的格式（PDF/EPS 图）替换为点击打开原始文件的链接片。引擎的版本锁定 article 样式表一次性注入 `<head>`（MathML 间距正确性的来源），组件覆盖表把 `--fl-*` 语义 token、字体与标题字号桥接到主题/字号系统（正文 `--markdown-body-font-size`、标题 `--markdown-hN-font-size`、引擎 rem 尺寸改写为 em 跟随内容基准）——主题与「设置→字号」对论文同样生效。渲染防抖 250ms；watch/手动刷新/滚动保留走 FilePreview 既有通路。无后端改动。

> v0.88 变更：**字号系统（纯前端、浏览器本地）**——两个基础字号：UI 字号 `--font-size-ui`（默认 12px，界面与控件文字）与内容字号 `--markdown-body-font-size`（默认 15px，聊天消息/markdown 文档/纯文本预览/终端的正文基准）；新 store `stores/typography.ts` 把两者内联到 `.app-shell`，整份配置只存 localStorage `viewer.typography.v1`（字号是 per-browser 偏好——屏幕尺寸与阅读距离因设备而异，不走 instance-store 服务端同步，与主题定义相反）。其余字号全部由基础字号经**精确分数系数** `calc()` 派生（`--font-size-ui-small` = ×11/12、H1–H4 = ×28/15、23/15、19/15、16/15、代码 = ×13/15，声明在 `.app-shell` 块以绑定内联基值——与派生色同一 var() 解析规则）；chat 消息紧凑渲染改挂内容基准（正文 ×4/5 = 12px，h1–h4 链接到对应 `--markdown-hN-font-size` ×5/7、17/23、15/19、7/8，故细节钉值会等比传入聊天）；终端 xterm fontSize 跟随内容基准（×13/15 = 13px，watch 实时更新 + fit）。设置面板新增「字号」组（外观之后）：两个基础字号输入 + 细节定制折叠区（界面小字/H1–H4/代码，每项默认「自动（计算值 px）」，「定制」以当前计算值为种子钉成显式 px，× 恢复自动——与主题高级定制同款交互）。主题高级定制中的 `bodyFontSize`/`codeFontSize` 两项**移除**（字号归浏览器本地字号系统，避免两个系统内联同一变量互相覆盖；`bodyLineHeight` 行高仍属主题）。**默认值逐项等于 v0.87 的固定字号（系数按现值取精确分数），升级后渲染零变化**；全仓约 50 处硬编码 px 字号清扫为 var/calc（9px=×3/4、10px=×5/6、10.5px=×7/8、11px=ui-small、12px=ui、13px=×13/12、14px=×7/6、20px=×5/3）。无后端改动。

> v0.87 变更：**§6.2 by-reference 数据面落地（文件图片预览）+ 总线帧上限守卫**——file-service 新增 RPC `file:_:ticket {path}`（签发 HMAC-SHA256 签名短效 ticket 绑定绝对路径，10 分钟有效期，密钥为每进程随机——重启即作废，ticket 按需签发即时消费，无持久化）与 `file:_:ticket:resolve {ticket}`（校验签名/有效期/文件仍在且为 regular，回 path/size/mtime/mime）；gateway 新增 `GET /api/files/raw?ticket=`：一条小 RPC 解析 ticket 后 `http.ServeContent` 流式吐字节（Range/条件请求内建；SVG 等 MIME 由签发方按扩展名显式映射，嗅探会错）。前端 files 图片预览从 `file:_:read` base64 data URL 切到 ticket URL（16 MB 内联上限随之删除）——此前大 PNG 的 base64 回复超过 1 MiB 内核帧上限被静默抽掉（只有 plugin 侧收到 frame_too_large），前端表现为 RPC 超时；JPG/PDF 无碍是因其载荷本就在上限内。`file:_:read` 增加硬守卫：编码后回复超帧上限（留 4 KiB 信封余量）即回 `too_large`，不再发注定被丢的帧。坑点记录：订阅前缀隐式全匹配意味着 `file:_:ticket` 同时收到 `file:_:ticket:resolve` 的帧——handler 须按精确 channel 分流。

> v0.86 变更：**composer 草稿绑定发送目标线 + 分支 tab 选择按窗口隔离**——①草稿从「每 chat 一行」改为「每 (chat, branch) 一行」：新表 `chat_drafts` 复合主键 (chat_id, branch_id)（"" = 主线；旧 `drafts` 表直接丢弃——草稿是瞬态数据，不值得迁移；`saveDraft` 用显式 upsert，因 BranchID "" 零值会让 GORM `Save` 误判主键未设而重复 INSERT 撞唯一约束）。RPC `chat:_:draft:get/set` 增可选 `branch_id`（缺省主线），广播 payload 同步携带；human send 只清目标线的草稿行，其他线的草稿不受波及。前端 ComposerBox 新增 `draftBranchId` prop = 发送目标线（恰好单选一个分支 → 该分支；全部/多选/主线 → 主线，与 sendBranch 口径一致）：切线即换草稿——旧线文本立即 flush（组件内 stash 仅在 flush 失败时保留，切回时优先于服务端行），新线无 stash 则拉服务端；同线跨设备实时同步语义不变。②分支 tab 持久化 key 加 per-window 前缀（sessionStorage `viewer.windowId.v1`：同 tab 的 F5/应用内 remount 存活，跨窗口/标签页各异）——同 profile 多窗口共享 localStorage，裸 viewKey 下两窗口互相覆盖选择（last writer wins），pane chrome 的 refresh remount 会捡到另一窗口的 tab 选择；旧裸 key 条目作一次性回读迁移（首次 persist 时删除）。

> v0.85 变更：**PDF 主题映射（纯前端表现层）**——files pane chrome 新增「跟随主题配色」开关 action（仅 PDF 预览时出现，`bi-circle-half`，缺省开，随实例持久化进 `FilesViewState.themeMap`）：PdfPreview 用隐藏的 SVG `feColorMatrix`（`color-interpolation-filters="sRGB"`）把页面亮度线性映射到活动主题的 canvas→text 线（白像素→`--color-canvas`、黑→`--color-text`，抗锯齿灰阶沿线插值），主题切换响应式重建矩阵。纯表现层：WebP 栅格、前后端两级缓存与服务端管线零改动，开关切换不重取不重挂（不进 `pdfKey`）；themed 页占位背景同步切 canvas 色避免暗主题白闪。已知边界：栅格化后文字与插图不可分，插图一并做双色调映射（图片多的 PDF 可逐 pane 关闭）；彩色文字去色到 bg↔fg 连线。
> v0.84 变更：**chat 多视图入口修正——点 chrome action 直接出新面板**——pane chrome「在新面板打开」action 改为在当前 pane 上强制 split 新 tile 并就地载入副本视图（`layout.openInstance` 新增可选 `opts.newPane`：跳过 openMode=replace 的原位替换与空 tile 复用，恒从 active pane 垂直 split）。此前 replace 打开模式下点该 action 会把当前 pane 内容顶替成副本视图，原聊天需手动重开。
> v0.83 变更：**pdfpage 白边裁切百分比化（横/纵双轴独立）**——RPC `file:_:pdfpage` 新增可选 `trim_x`/`trim_y`（整数 0–100，缺省 100 = 切到内容包围盒，0 = 不切，中间按比例保留各侧白边；越界或非整数报 invalid_request）。渲染管线改为 convert `%@` 探测内容包围盒（不再实际 `-trim`；空白页得退化零尺寸盒，与病态盒一并以整页回退），再按百分比逐轴插值出裁剪矩形，裁剪与 alpha 压平、WebP 编码并成一次 convert；缓存 key 加入 trim 参数（旧条目自然 miss 后由 LRU 淘汰）。前端 files pane chrome 新增「页边距裁切」action（仅 PDF 预览时出现）弹出横向/纵向两条百分比滑杆：拖拽只动草稿值，松手（change）才提交——提交值入 FilesViewState 随实例持久化（旧记录缺省 100），PdfPreview 因 key 变化重挂、缓存 key 同步携带 trim。
> v0.82 变更：**chat 多视图（同一聊天多 pane 并排）**——pane 身份拆分为**聊天身份/视图身份**：视图实例 id = `chatId`（主视图）或 `chatId#<随机后缀>`（副本，由 pane chrome「在新面板打开」action 创建）；RPC/订阅寻址用拆分出的 chatId，分支 tab 选择/消息缓存/输入会话按视图 id 各自独立（主视图的存储 key 与旧口径相同，既有 tab 选择无损）；dock「聊天开着」判定改前缀匹配（任一视图开着即视为开，已读/dock 过滤语义不变）；视图钉住单个非主线分支时 pane 标题追加分支名以区分并排视图；插件级 input-session sender 的 `chat_id` 同样拆后缀（pane 关闭后的投递路径）。两个视图可向不同分支并行发消息——后端 busy/queue 本就按 `(chat, branch)` 线键串行化，零后端改动。
> v0.81 变更：**主题定义迁服务端（instance-store），活跃主题留浏览器**——主题定义（含内置主题的编辑与全部自定义主题）从 localStorage 迁至 instance-store 核心插件（plugin `shell` / instance `themes`，整值 `{themes:[...]}`，§7.2/C2 同一机制），新建/编辑/重命名/删除由此跨重启、跨浏览器、跨机器保留；`instance-store:shell:themes` mailbox 在打开的浏览器间实时同步，每次总线（重）连全量对账（server wins），本地变更乐观生效后 fire-and-forget 复制到服务端。**活跃主题 id 仍为浏览器本地**（`viewer.theme.active.v1`）——每台设备可默认不同主题，指向被他人删除的主题时回退 `light`。`viewer.themes.v2` 降级为启动缓存（启动即时应用、连上服务端即被替换）兼一次性种子源（服务端无记录且本机有缓存时由首个连接的浏览器上行播种）；无后端改动。
> v0.80 变更：**主题系统 v2（基色派生模型）**——①主题 = 4 个基色（背景 `--color-canvas` / 面板 `--color-surface` / 文字 `--color-text` / 主题色 `--color-accent`）+ 高级覆盖表；其余全部 `--color-*`/`--markdown-*`/`--syntax-*` 默认值由基色经 `color-mix()` 在 `styles.css` 的 `.app-shell` 块上派生（custom property 的 `var()` 在声明处解析，故派生公式必须声明在 `.app-shell` 才能绑定内联基色）；明暗不再是主题属性——`data-theme` 由 canvas 亮度自动算出，仅门控语义色/语法色板/遮罩/accent-hover 方向等 scheme 常量。②消息样式（markdown/syntax 颜色）并入主题派生体系（正文/标题/代码文字 ← 文字色，加粗/链接 ← 主题色，代码底 ← 浮起面），**按主题各自独立**——修复 v0.30 起 markdownStyle 覆盖明暗共用且内联压掉深色默认值的缺陷；`stores/markdownStyle.ts` 与 `viewer.markdownTheme.v1`/`viewer.themes.v1` 两个旧 localStorage key 删除（不迁移）。③设置 UI 收成一个「外观」组：主题下拉 + 新建/重命名/删除 + 4 个基色 + 实时预览 + 「高级定制」折叠区（界面/语义色/消息三组，每项默认「自动」，点「定制」以当前计算值播种，× 恢复自动）；高级覆盖经 `theme.setOverride` 内联在 `.app-shell` 上，优先级高于派生默认。
> v0.74 变更：**file-service 文件变更监听 + 打开文件自动/手动刷新**——①新增 RPC `file:_:watch {path, watcher}` / `file:_:unwatch`：watcher id 由调用方生成、按 path 引用计数，条目 TTL 120s（前端每 60s 重发 watch 续约），崩溃的浏览器不泄漏；watch 应答即当前基线 `{exists, sha256?, mtime?}`。②变更检测单一产线：fsnotify 监听**父目录**（覆盖编辑器原子保存 rename 与删除重建）→ 按 path 300ms 防抖 → 与 30s 全量巡检（覆盖 inotify 静默失效：队列溢出、网络盘）汇入同一 verify——stat → 缓存 hash → 摘要真变才广播 `file:_:changed {path, exists, sha256?, mtime?}`（touch 不触发）；事件驱动的 verify 先作废 hash 缓存（ext3 等粗 mtime 粒度下同尺寸重写 (size,mtime) 不变，巡检路径保留缓存作为权衡）。③`file:_:hash`/`resolve` 改用共享 (size,mtime)→sha256 缓存。④前端 files：FilePreview 打开即 watch + 订阅 `file:_:changed`（path 匹配才动），命中重读（text/markdown 保留滚动位置，PDF 重挂组件——页缓存 key 含 mtime 自动失效）；续约应答 digest 漂移即重载（后台 tab 节流/断连漏事件的闭环兜底）；删除事件显示「文件已被删除或移动」，重建后自动恢复；pane chrome 新增手动刷新 action（直接强制重读，不经事件）。范围：只监听打开的文件，不含目录树刷新。
> v0.73 变更：**launcher 实例契约 + files 文件夹 pin 成为启动器**——①`DockInstance` 新增 `clickCreates`：标记的实例条目点击 = 调 `provider.create(instanceId)` 新开实例，而非聚焦自己（`create` 签名扩为可选接收来源实例 id）；launcher 条目是唯一允许带 Dock 动作按钮的条目例外——provider 实现 `remove(instanceId)` 钩子时，hover 显示 × 删除该入口（v0.42 的 remove 契约删除针对普通实例，此处为 launcher 限定恢复）。②files 的**文件夹 pin（pinned 且无打开文件）即 launcher**：点击新开一个以该目录为初始 dir 的实例，同一文件夹可开任意多个；launcher 自己的 pane 永不打开，状态冻结在 pin 时刻。③files 文件列表跟随打开的文件：打开文件或采纳恢复记录时，目录定位到文件所在目录。
> v0.72 变更：**files 实例状态迁入 instance-store + 文件列表开关收进 pane chrome**——①files 插件的实例注册表与 per-instance 视图状态（dir/打开文件/mode/overlay）从 localStorage 迁至 instance-store 核心插件（§7.2/C2：`instance:_:list/set/delete`，每实例整值 JSON），pin 的实例由此跨重启、跨浏览器、跨机器保留；`instance-store:files:*` mailbox 在打开的浏览器间实时同步变更，本地变更乐观生效后 fire-and-forget 复制到服务端，每次总线（重）连做一次全量对账。未 pin 实例语义不变（无 pane 托管即剪枝）；被另一浏览器误剪枝的存活 pane 在下一次状态写入时自愈重建记录（upsert 语义）。②文件列表 overlay 的开关从 pane 内悬浮按钮收进 pane chrome actions（icon + active 态，默认打开），与全部实例级动作统一（v0.42 口径）。
> v0.71 变更：**pdfpage 自动切边 + 第三档分辨率**——渲染管线 mutool draw 后增加 convert 白边裁切（先压平 alpha 使透明背景按白色计，fuzz 5% `-trim`；病态裁切 <32px 或面积 <5% 原页时回退整页，空白页保持原样）；响应新增 `image_width`/`image_height`（切边后实际像素，供前端校正占位纵横比）；缓存文件名带尺寸后缀 `<hash>-<W>x<H>.webp`（key 不变，旧命名条目自然 miss 后由 LRU 淘汰）。前端 PDF 预览升三档：可见页 1x→2x→3x 顺序升档（3x 待 2x 完成后触发，预取仍只取相邻页 1x），升档失败静默保留已有档位，仅一页无任何图可显示时才报错。
> v0.70 变更：**file-service 增加 PDF 逐页栅格化能力**——新增 RPC `file:_:pdfpage`：输入 `{path, page, scale}`（page 1 起；scale 钳制 [0.25, 3]、渲染像素 ≤24M、原始 WebP >700KB 自动降质重编码以守住 1 MiB 帧上限），输出 `{path, page, pages, mtime, page_width, page_height, dpi, mime, encoding, content}`（WebP base64）。渲染管线 mutool draw（PNG）→ ImageMagick convert（WebP q80），同 key 并发渲染去重、并发度 2、超时 120s；磁盘 LRU 缓存 `<data>/pdf-pages/`（key=path+size+mtime+page+dpi，预算 1 GiB，命中刷新时钟，超预算按最旧淘汰至 80%）。用途：viewer.files 的 PDF 预览（低档先上屏、可见页升档、相邻页低档预取）。总线二进制编码升级（MessagePack over WS binary frame）暂缓，见 §16-12。
> v0.69 变更：**composer 草稿跨设备同步**——chat 新增 `drafts` 表（每 chat 一行，整值覆盖，按到达顺序 last-write-wins，上限 64 KiB）与 RPC `chat:_:draft:get`/`chat:_:draft:set {chat_id, text, source}`；每次 set 广播 `chat:_:draft:sync {chat_id, text, updated_at, source}`（事件名避开 RPC 前缀——bus 订阅按字段前缀匹配，同前缀会把 RPC 帧也投给事件订阅者）。人类消息落库即清草稿并广播空文本（自动/loop 派发不清）。前端 ComposerBox 挂载拉取、400ms 防抖推送、订阅实时应用，本端回声按 `source` 过滤。
> v0.68 变更：viewer.loop 新增 `min_interval_seconds`（最小触发周期，默认 0=立即续轮）——从上轮投递时刻起算，不足周期不投下一轮；等待不延长总时限。前端新建表单同步暴露（分钟粒度）。
> v0.67 变更：新增核心插件 **viewer.loop**，通过 chat 总线驱动固定角色与分支的目标迭代，独立 `loop.sqlite3` 保存调度状态。chat 新增通用自动调度租约与 fencing、分支暂停门控、dispatch 幂等键与持久化状态查询；用户插话暂停续轮，未知旧代任务不自动重放。默认 20 轮/60 分钟，进度文件 + 完成声明必经 LLM 验收，ChatPane 嵌入控制与迭代详情。已确认的完整合同见 [loop-plugin.md](loop-plugin.md)。
> v0.66 变更：**分支重定位为纯 context 分区 + 手动归档（by the way 模式）**——①分支不再绑定属主角色：chat 视为 working group，分支只是其中一个"私聊分隔间"；`branch_id` 派发的角色选择与主线**完全一致**（显式 role_ids 或 LLM 路由、可多 role；`force_new_session`/`parallel_dispatch` 均生效，v0.63 起的互斥置空取消），唯一区别是 context 与 session 按分支隔离：每个 role 续接自己在该分支上的 session lane（role × branch 键 `chat\x00role\x00branch\x00<branch>`，resume 源 = 该 role 在分支上最新 turn 的 session），无 lane 或 force_new 时开 fresh session 并以分支 lineage 构建 context——**开分支 = 带 lineage 上下文的新 chat**，write/review 双分支这类模式由此直接成立。②新增 `chat:_:branches:archive` `{chat_id, branch_ids}`：**不合并直接归档**（在途 turn 拒绝、已归档报错、空分支可归档）；archive-only 行无 `merge_message_id`，`branchesMergedInto` 谓词加 `merge_message_id != ''`，其 turns 不进入任何线的 lineage——by-the-way 旁支问答与主线 context 完全隔离；**恢复（unarchive）为保留功能，暂不实现**（归档行仍在 `已归档` 里只读可查）。③`merge-confirm` 目标为分支时，摘要钉给该分支最新 turn 的 role（仍为 chat 成员时，显式 role_ids），不再落入 LLM 随机路由。④前端：分支上 composer 行为与主线完全一致（角色选择器不再置灰、rolePickHint 机制移除、new session/send-now 开关生效）；「发送到」标注统一为「分支名 → 所选角色或自动路由」；分支条在选中集合含活跃分支时出现「归档」按钮（confirm 后归档并回主线）；「已归档」同时收纳合并与手动归档分支。
> v0.65 变更：**分支条交互修订 + 空分支首轮角色选择生效**——①分支条 tab 改**单击单选**（查看/锁定发送目标），Ctrl/⌘+点击才进入多选（多选集合即合并选择，规则不变：含主线合主线、否则合进最先点选者）；「全部」仅为查看全部线，不再构成合并选择（v0.64 的常开多选取消）。②分支条排序定稿：全部 → 主线 → 各活跃分支 → 已归档。③**空分支首轮尊重 composer 角色选择**：branch_id 派发在前端补上 role_ids（分支尚无 turn 时），显式 role_ids 跳过 LLM 路由、首轮即定分支属主；分支已有 turn 后 role pick 不再发送（后端续接属主、本就会忽略）。④非空分支续接时 composer 角色选择器置灰并提示「角色固定为属主」（防误导）；「发送到」标注细分：分支续接显示属主角色、空分支首轮显示所选角色或自动路由。
> v0.64 变更：**分支 fork 点 + turn 父链 + 多选合并（分支 DAG 化）**——①`turns` 表新增 `prev_turn_id`（beginTurn 盖章：分支线取分支最新 turn、首轮取 fork turn；lane 续接取该 session 最新 turn；其余取主线最新 turn），turn 由此形成可回溯的 commit 链。②`branches` 表新增 `fork_turn_id`/`parent_branch_id`（分支点：允许从主线或任何活跃分支的任意 turn 分叉，多级成 DAG；归档分支的 turn 不可再分叉）与 `merged_into_branch_id`（合并目标，空 = 主线；旧归档行零值天然归属主线）。③`branches:create` 新增可选 `from_turn_id`（校验同 chat、所在线未归档），空名称默认 `分支NN` 自动编号。④合并目标泛化：`branches:merge`/`:merge-confirm` 新增 `target_branch_id`（空 = 主线），目标须活跃且不在被合列表；摘要 dispatch 进目标线（目标为分支时即该分支的续接 turn），源分支归档并记录 `merged_into_branch_id`。⑤context 构建改 lineage 口径：fresh 首轮与 role-switch bridge 的"上一条消息"沿本线 turn 集合回溯（本线 turns + fork 链上各父线截止 fork turn 的 turns + 递归并入 merged_into 本线的分支 turns，统一按时间排序），摘要+原始尾巴预算规则不变；合并后目标线的 context 把被合分支 turns 按时间交错并入，视同从未分叉。⑥前端：分叉入口从分支条 ＋ 移到每个 role turn 盒顶条的分叉按钮（归档线的盒不显示）；分支条 tab 改多选（点选切换、全部 = 全选、已归档只读可加入查看），选中集合即合并选择——含主线则合进主线，否则合进最先点选的分支；发送目标 = 恰有一个活跃分支被单独激活时续接它，否则主线。
> v0.63 变更：**命名分支 + 合并回主线（chat 并行工作线管理）**——①分支为独立持久化记录（`branches` 表：name/role/latest session/archived_at/merged_through_turn_id/merge_message_id），`turns` 表新增 `branch_id` 列（beginTurn 时盖章）——标签身份不再派生自 provider session，换模型/session 重建不会凭空多出标签。②`chat:_:dispatch` 新增 `branch_id`：有 turn 的分支续接其最新 session（branch 级 runtime/busy key `chat\x00role\x00branch\x00<branch>`），空分支首轮由选中 role 的第一位开 fresh session（分支单 role；与 force_new_session/parallel_dispatch 互斥置空）；匿名 `parallel_dispatch` 自动为每个启动 role 建分支（名取消息前 12 字符，多 role 后缀 role 名），reply 带 `branches`。③分支管理 RPC：`chat:_:branches:create`（即建即持久化）/`:patch`（重命名）/`:delete`（仅零 turn 未归档）；`chats:list`（带 chat_id）新增 `branches`（含已归档），新增 `chat:_:branch` feed（created/updated/archived/deleted），turn feed 各 phase 帧带 `branch_id`。④合并：`branches:merge` `{chat_id, branch_ids}` 校验（同 chat、未归档、非空、无在途 turn——运行中的分支等结束后再合并）后由 LLM 基于各 turn 摘要（缺摘要回退截断转录）生成**可编辑**合并摘要（各分支成果/代码改动与验证/分支间的冲突/待办）+ 每分支 cutoff turn；`branches:merge-confirm` `{chat_id, summary, branches:[{id, cutoff_turn_id}]}` 复核后把摘要作为普通 dispatch 送入主线，随后归档分支并记录 cutoff（避免重复导入）与 merge_message_id（关联主线摘要消息）。⑤前端分支条常驻 composer 上方：主线（默认）/分支 tab/全部/已归档 N/＋；激活分支 tab = 过滤 + 锁定续接，双击重命名；composer 上方常驻「发送到：主线/分支名」标注；合并模式多选 → 摘要编辑卡 → 确认归档；主线摘要消息带「已合并分支」卡片可展开查看原始对话（只读）。合并是对话成果合并——共享工作目录的代码冲突由摘要在「分支间的冲突」节列明。v0.60 的 lane 条被分支条取代（lane 续接 API `continue_turn_id` 保留）。
> v0.62 变更：**chat 记忆写入（retain）**——chat 插件把每条可见消息（dispatch 时的用户输入 + turn 完成时的各 role 最终回复）异步 retain 到 Chat 级 Hindsight bank，带真实时间戳与 provider/role/message id 元数据；per-chat bank 覆盖所有 role/agent/provider（agent 自有 memory 只见单个 agent 的 session）。首次 retain 前自动 PATCH bank 关 auto-consolidation；SQLite 仍是 source of truth，bank 是派生索引，retain 失败仅记日志。新增配置 `hindsight.retain_enabled`（默认 true）/`retain_timeout_seconds`（默认 30，服务端同步抽取）。
> v0.61 变更：**排队消息可取消/可原位编辑**——①chat 新增 `chat:_:queued-cancel`（`{chat_id, dispatch_id}`：摘除该 dispatch 的全部排队条目（多 role dispatch 每 busy role 一条）、删除其 user 消息行并在 `chat:{id}:message` 推 `{id, deleted:true}` 墓碑帧）与 `chat:_:queued-update`（`{chat_id, dispatch_id, message}`：原位改写排队条目文本 + user 消息行，**排队位置不变**）；条目已开始执行时两者均回 `not_queued`。②队列可观察：`chats:list`（带 chat_id）新增 `queued_messages` 快照（message_id/dispatch_id/role/position/enqueued_at），新增 `chat:_:queue` feed——每次队列变动（入队/出队/取消/编辑）推全量快照，pane 整量重seed。③前端 query box 顶条新增 queued chip（沙漏图标，与 running chip 同款两次点击确认取消）+ 铅笔按钮（文本载入 composer 进入编辑模式，下一次发送走 queued-update 原位更新；编辑中条目开始执行则 queue feed 自动退出编辑模式）。
> v0.60 变更：**session lane + lane 续接（chat 并行任务的可视化与续接）**——①`turns` 表新增 `session_id` 列（turn 拿到 runtime 后盖章），同一 provider session 的 turn 链 = 一条 lane；`chats:list`/`blocks:list` 新增 `turn_sessions`（turn_id → session/dispatch/role/started_at 映射），turn feed 新增 `phase:"session"` 实时帧。②`chat:_:dispatch` 新增 `continue_turn_id`：跳过 LLM 路由、派给该 turn 的 role、显式 resume 该 turn 的 session（lane 级 runtime/busy key `chat\x00role\x00lane\x00<session>`，与 canonical/throwaway key 互不抢锁；lane 恰为 role 的 canonical session 时回落 canonical 路径、stored 指针保持权威）；session 在飞时续接进 lane 级队列，在途 turn 结束由 relay 直接 kick 该 lane 队列（throwaway key 无 busy 锁可释）；续接显式覆盖 `new_each_run` 策略、永不改写 `role_sessions` 的 canonical 指针，与 `force_new_session`/`parallel_dispatch` 互斥（置空）。③前端 lane 条（≥2 条 lane 时出现在 composer 上方）：「全部」+ 每 lane 一个 tab（role 名+序号、running 带 spinner）；**激活 tab = 时间线过滤到该 lane 且下一条消息默认以 `continue_turn_id` 续接它**（看哪条接哪条）；并行 send-now 的 throwaway session 由此从一次性变为可寻址、可续接的 lane。
> v0.59 变更：**活动折叠口径放宽 + 浮动还原不再顶替**——①chat 第一级折叠计入全部小灰行活动（tool_call/tool_result/command/file_change/thinking/error），仅正文文本打断分组，连续 ≥3 条收成 `Tools ×N`；②浮动 pane 放回（`dockFloating`）不再经 `openInstance` 顶替现有内容：平铺三模式在叶端追加新 tile（末位 tile 为空则直接填入），自由模式替换 active pane。
> v0.58 变更：**持久化全局 input session + composer pin/overlay**——输入草稿、目标 plugin/pane/instance、角色选择、一次性发送选项与 pin 偏好从 Composer 组件提升到 `inputSessions` 全局 store，并写 `viewer.inputSessions.v1` localStorage；插件在激活期注册 send adapter，pane 存在时可注册 runtime sender 保留 optimistic UI，pane 关闭后仍由插件 adapter 投递原目标。voice context 同步持久化到 `viewer.voiceContexts.v1`，MediaRecorder 不再随 VoiceInputButton 卸载取消；workspace bar 显示 active input 的 draft/recording/processing/sending 状态及停止/发送按钮。发送录音中的 session 必须先 graceful stop、等待 voice final/LLM refine 后再 dispatch，成功才清稿并清 voice session，失败保留全部内容。Chat Composer 默认 pin 在底部；取消 pin 后失焦收成 pane 右下角半透明按钮。浏览器刷新无法延续 MediaRecorder，但刷新前草稿/partial transcript 恢复为可编辑 ready/idle 内容。
> v0.57 变更：**工具活动两层折叠 + 语义化详情 + Codex command 聚合**——同一 turn 内连续 3 条及以上 tool_call/tool_result/command/file_change 在前端收为一条稳定的 `Tools ×N` 行（文本、thinking、error 均打断分组）；展开第一层看逐项，逐项仍可展开第二层。单项外层按 execute/read/edit/search 等显示图标、类型与命令/路径摘要（220 字符封顶），内层按 Command/Path/Input/Arguments/Output/Changes 等字段格式化（总预算 9000 字符，超限显式省略），不再直出裸 JSON。ACP adapter 读取 Hermes 嵌套 `content[]` 和 locations；Codex adapter 把 commandExecution 的 started/outputDelta/completed 用 item id 归一为同一 activity，chat 侧聚合 stdout delta，完成态 aggregatedOutput 覆盖增量缓存，因此一次命令只占一条工具项。
> v0.56 变更：**四模式平铺 + 全局 pane chrome**——split tree 继续作为 pane 集合与自由布局的结构源，shell 增加自适应主次（每层按当前区域长边对半切、首 pane 恒占根区域一半）、横向等宽、纵向等高、自由分割四种持久化布局。前三种由算法唯一决定 geometry，新 pane 统一追加到叶端、隐藏物理 split/resize 操作；自由模式保留 active pane 横/纵 split 与比例拖动。原每 pane 标题栏提升为 workspace 单一共享抬头，显示 active pane 的 title/status/插件 actions/controls 与公共动作；tile 本身只用 accent 边框标 active。新增向树根/叶端逐格移动（交换相邻 tile 内容，连续操作可达首/末）；浮动 pane 仍脱离全部 tiling mode、自带可拖标题栏，dock 时按当前模式放回。
> v0.55 变更：**外部插件入口以在线注册表为准 + 无主资产启动清扫**——①shell loader 的加载/卸载对账从只看 `plugins:_:assets` 改为取 **assets ∩ `plugins:_:list` 交集**：资产在而后端不在线的插件不再有 Dock 入口与可打开 pane（v0.39 起资产库持久化于磁盘、gateway 启动重建邮箱，与插件存活无关——删除插件时若绕过 `supervisor:_:delete`（其内部会顺带 `assets:remove`），残留资产会让死插件的图标一直可点、打开后 RPC 必失败）；断线即走既有逻辑卸载路径，重连自动恢复入口。②supervisor 启动 30s 稳定窗后做一次**无主资产清扫**：`plugins:_:assets` 中既不在 registry.json（含 disabled 条目）也不在线的 id，逐一经 `gateway:_:assets:remove` 回收（磁盘与邮箱同清）；standalone 插件下次启动由 SDK 重推资产自动恢复。
> v0.54 变更：**LLM 每模型默认请求参数**——`plugins.llm.active` 与 `profiles` 新增可选 `extra_body`（JSON 对象）：作为该模型的默认请求字段并入每次出站调用（WS `llm:_:complete` 与 HTTP facade 共用），调用方逐 key 覆盖（RPC `extra_body` / HTTP 请求体同名字段优先），如 `{"reasoning_effort":"medium"}` 设默认 thinking 档位；设置 pane 新增「默认请求参数」JSON 编辑。实测 llama-server 下 `chat_template_kwargs.enable_thinking=false` 与 `reasoning_effort` 并存时前者生效，voice 低延迟路径不受影响。
> v0.53 变更：**LLM HTTP 可观测性 + 容器接入**——HTTP 配置增 `expose`：false 仅 `127.0.0.1`，true 绑定 `0.0.0.0` 供 LAN / `host.docker.internal` 使用。每个 `/v1/chat/completions` 返回 `X-Viewer-LLM-Request-ID`，并向 `viewerd.log` 写一条结构化 `llm HTTP completion`：调用方原始 body、覆盖 active model 后的实际上游 endpoint/body、上游/客户端状态、返回 body、错误、来源与耗时；API Key 永不记录，响应日志上限 4 MiB并显式标 `response_truncated`。Hindsight、infod、gaokao-bank、voice-service 的默认/运行配置统一改指端口 18731。
> v0.52 变更：**LLM 本机统一 HTTP 接口**——`llm` 插件新增可热开关/换端口的 loopback HTTP facade（配置 `plugins.llm.http {enabled,port}`，设置 pane 直接配置并显示运行/错误状态）：`POST /v1/chat/completions` 透明转发 OpenAI 兼容请求/响应（含 streaming），强制用 `plugins.llm.active.model` 覆盖调用方 model；`GET /v1/models` 返回当前模型，`GET /health` 探活。监听固定 `127.0.0.1`、无额外鉴权，供同机 Hindsight/infod/gaokao 等统一指向；切换 active 后 Viewer 总线调用和所有 HTTP 调用同步生效。RPC `llm:_:http:configure/status` 负责原子换监听与状态观测，端口占用不阻断 Viewer 启动。
> v0.51 变更：**语音对话历史按协议 JSON 存储**——voice-control 的 assistant 历史轮次一律存规范化 `{"say","entry_id"}` JSON（直答/失败记 `entry_id:"none"`，成功命令记实际条目 id），与系统模板要求的输出格式同构：v0.50 前历史里存的是纯朗读文本，模型从第二轮起模仿历史、丢掉 JSON 外壳，表现为「念了已打开聊天但没派发任何条目」（open_instance effect 未追加、pane 不开）；折叠压缩时摘要器拿到的仍是解包后的朗读文本。
> v0.50 变更：**语音控制可观测性 + prompt 模板可配置**——①**交互日志**：voice-control 内存 bounded ring（100 条）记录每轮交换（转写、LLM 原始输出、命中条目/invoke channel、effects、LLM/invoke 耗时、前端状态机相位——command RPC 新增 `phase` 字段上报）与状态事件（开关会话、上下文折叠、主动播报），经 retained mailbox `voice-control:_:log` 全量镜像（新订阅者立即拿到全量历史），另有 RPC `voice-control:_:log` 快照与 `voice-control:_:log:clear` 清空。②**prompt 模板可配置**：系统模板（占位符 `{{catalog_section}}`）与摘要模板（`{{summary}}`/`{{turns}}`）存 config-store `plugins.voice-control`（`system_template`/`summary_template`），逐调用重读、缺省/空值回退内置默认——改即生效，无需重启；RPC `voice-control:_:prompt {text?}` 返回生效模板 + 内置默认 + 当前会话摘要/历史 + 实时渲染的完整 messages 预览。③**debug pane**：voice-control 前端不再是纯 headless——新增 singleton Dock pane（bi-mic「语音控制」）三 tab：日志（live）/ Prompt（模板编辑 + 预览）/ 功能目录（merged catalog 按插件分组），头部常显状态机相位。
> v0.49 变更：**语音对话化 + catalog 频道名修复**——①**catalog mailbox 改三段频道名** `voice-catalog:_:<plugin>`（订阅 `voice-catalog:_:*`）：v0.48 的两段名 `voice-catalog:<plugin>` 触发 kernel `invalid_channel`（频道至少三段，§5.2），发布被异步拒绝、合并目录恒空——症状为语音只会回「还没有可语音操作的功能」。②**命令解析升级为连续语音对话**（§8.11）：`voice-control:_:command` 不再是一次性意图匹配，每句转写携带 系统规则 + 功能目录 + 对话摘要 + 最近轮次 调 `llm:_:complete`，模型输出 `{"say","entry_id"}`——`entry_id=none` 时直接朗读 `say`（可回答「有什么功能」等自由提问/闲聊），命中条目才 invoke（朗读插件返回的执行结果 say）。③**对话上下文与压缩**：voice-control 内存保存 per-session 历史（user/assistant 轮次）+ running summary；摘要+历史超过字符预算（3000）时把最旧轮次折叠进摘要（LLM 压缩，至少折一半、不够续折、恒保留最新 4 条；压缩失败直接丢弃最旧部分不阻塞对话；硬顶 40 条）；`voice-control:_:enable` 切换即重置会话。④**thinking 关闭**：`llm:_:complete` 新增 `extra_body`（原样并入出站请求体，端点特定，严格端点可能拒为 400）；voice-control 全部调用带 `chat_template_kwargs.enable_thinking=false`。
> v0.48 变更：**语音控制全局化 + LLM 转发层**——①新 core plugin `llm`（§10.2 C6）：唯一 RPC `llm:_:complete` 纯转发 OpenAI 兼容端点，配置 `plugins.llm`（`active` + 前端管理的 `profiles` 库，逐调用重读），设置 UI 迁为 llm 插件自己的 singleton pane，启动一次性迁移 `plugins.viewer-chat.llm*`（仅当目标为空）；chat 的 dispatch router / turn summary / voice 全部改走此 RPC。②新 core plugin `voice-control`（§10.2 C7，§8.11 重写）：语音控制从 chat pane 级提升为 **shell 全局连续 loop**——Dock-foot 新通用扩展点 `createDockActions`（图标/title/active 响应式 getter，任意插件可注册全局动作按钮）的耳机 toggle + 全局 Ctrl+Shift+M；条目发现 = `voice-catalog:*` retained mailbox（取代广播-应答，无启动时序窗口）；执行 = `entry.channel` RPC 返回 `{ok, say, effects[]}`，`open_instance` effect 由 voice-control 自动追加；插件私有 effect 经 retained mailbox `voice-fx:<plugin>:<instance>`（nonce 去重 + 30s 过期）交接目标 pane，口述/确认回路留在 pane 内、完成后 publish `voice-control:_:resume` 恢复 loop。③主动播报：订阅 `chat:_:turn`，loop 开启时 turn 完成自动念摘要（error 直接念失败，cancelled 静默），前端 toggle 同步 `voice-control:_:enable`。composer 耳机按钮删除；v0.47 的 pane 级命令控制器废弃。
> v0.47 变更：**语音命令 slice 1（§8.11 Voice Actions）**——chat 插件新增 RPC `chat:_:voice:command`：语音转写 → LLM 意图解析（catalog = 每聊天一条 open_instance 条目 + read-latest/dictate/stop/status 四个动作条目）→ 执行并返回 `say` 口语行 + effects；read-latest 经 LLM 改写为可朗读摘要（失败回退去代码围栏+截断）。前端 composer 新增语音命令按钮（快捷键 Ctrl+Shift+M）：录音复用既有 voice 链路（命令跳过 refine），端点检测 = 客户端静音检测（命令/确认 2s、口述 4s 尾静音自动结束），确认回路关键词（发送/取消）只在短确认语句上本地匹配，TTS = 浏览器 SpeechSynthesis。条目/效果/结果形状按跨插件通用设计，后续可提升为全局注册表而不改 chat 实现。
> v0.46 变更：**dispatch router 走共享 LLM helper + 失败落日志**——`routeWithLLM` 不再手写 HTTP，改调 `llm.go` 的 `chatCompletion`（endpoint 统一归一化：缺 `/chat/completions` 后缀自动补）。此前 router 裸 POST 到 `config.Endpoint`，配置为 `http://host/v1` 形式时打到 `/v1` 根路径必 404，症状为「不指定角色/模型必失败、指定即跳过路由成功」。router 失败现在写 `slog.Warn("chat dispatch routing failed")` 到 viewerd.log（此前只回 RPC 错误、服务端无痕）。
> v0.45 变更：**chat LLM 配置库 + dispatch 超时修复**——①模型 tab 改 §8.9 master-detail：config-store 新增 `plugins.viewer-chat.llm_profiles`（前端管理的配置库，首次打开播种 llama-server/Ollama 两条，删空不回填），active 仍是 `plugins.viewer-chat.llm`（逐调用重读、即时生效不变），新增 `timeout_seconds` 字段。②超时修复：共享 `http.Client` 去掉 30s 硬顶（此前把 summary 配置的 60s 静默截断为 30s），各调用方自管 ctx——router 用 `llm.timeout_seconds`（默认 60）、summary 用 `turn_summary.timeout_seconds`、hindsight 用 `hindsight.timeout_seconds`。
> v0.44 变更：**计划重启可取消 + 前端状态可见**——①新增 `DELETE /api/admin/schedule-restart`（v0.42「不设取消」语义废除）：armed/building/failed 一律归位 `none`，幂等；进行中的构建不杀进程、跑完但不再武装（building→armed/failed 转换改 CAS，取消后 CAS 失败即弃）。agent 经 HTTP 的完整闭环：POST 计划、GET 查询、DELETE 取消。②Settings 后端区「空闲时重启」改 toggle：按钮实时反映 GET 状态（mount + 5s 轮询，覆盖 agent 经 API 武装的计划），building/armed 态点击即取消，下方状态行常显四态文本；等待循环新增「状态归 none = 已被取消」退出路径。③Dock 底部新增计划重启指示器（15s 轮询 GET）：building/armed 警告色时钟图标、failed 危险色告警图标，点击打开 Settings。④flat 风格：Dock 侧边栏展开/固定态阴影移除（overlay 展开不再投影）。
> v0.43 变更：**计划重启带构建（取代 v0.42 的纯武装语义）**——`POST /api/admin/schedule-restart` 改为先在后台跑 `web/build-release.sh`（与 build-restart 共用同一构建守卫 `buildMu`，冲突返回 409），构建成功才武装等空闲看门狗：不构建直接重启只会加载同一旧二进制，重启无意义。构建失败不武装、状态落 `failed`；新增 `GET /api/admin/schedule-restart` 状态端点（`none|building|armed|failed`），前端据此区分「构建失败」与「等空闲」，失败即停止轮询并提示构建日志位置；`failed` 态可再次 POST 重新武装。状态机纯内存，重启即丢。同时落地 shell 浮动层：pane 可经抬头按钮提出 split 树成为浮动面板（拖动标题栏移动、右下角拉伸、点击置顶、可放回布局或关闭），Dock 点击已浮动实例改为置顶而非重复打开。
> v0.42 变更：**Dock 去按钮化 + 计划重启 + 构建时间戳**——①Dock 条目的 hover pin/终止按钮全部移除，实例级动作统一收进 pane chrome（§8.7/§8.8）：singleton 条目改为无条件常驻（localStorage `viewer.dock.singletonPinned.v1.*` 机制废弃），`DockProvider.remove` 契约删除；terminal 的终止 = pane chrome danger action（杀 PTY + 关 pane），plain close 只摘 pane、PTY 与 Dock 条目保留（scrollback 可回看）；files 沿用 pin+关闭剪枝语义。②gateway 新增 `POST /api/admin/schedule-restart`（C4）：一次性武装延迟重启，watchdog 每 5s 经总线 RPC 查空闲（`chat:_:chats:list` 的 `running_chat_ids` 为空 + `voice:_:sessions` 无活动 relay），空闲即走 v0.34 优雅重启路径；armed 标志纯内存，不设取消。voice 新增 RPC `voice:_:sessions` 返回在途 relay id 列表。③前端构建时间戳：vite `define` 注入 `__BUILD_TIME__`（每次 build 重算），Dock 底部展开时显示本地时间 "YYYY-MM-DD HH:mm"。
> v0.41 变更：**插件主题集成（§8.10）**——主题变量表新增 `--color-titlebar` / `--color-titlebar-text`（pane 抬头纯色可配，settings 主题编辑器同步加项）；shell 新增插件通用样式 class 族（`.v-bg-*` / `.v-fg-*` / `.v-title` / `.v-panel`），插件用 class 即跟随活动主题（含亮暗切换）；消息样式覆盖新增行内代码文字色与代码块文字色两项。
> v0.40 变更：**chat 渲染窗口 + 流式批刷（A.7）**——①ChatPane 常驻 DOM 封顶为渲染窗口（`WINDOW_MAX_MESSAGES`=300 条消息，常量可调）：超出按页（50 条）驱逐，方向跟随浏览意图——流式/向下追赶驱逐顶部（按 DOM 高度差补偿 scrollTop，视口内容不动），向上深读历史驱逐底部；被驱逐页留在服务端，由既有 `before`/`after` 复合游标透明重拉，blocks 随窗口同跨度裁剪。②**detach/reattach 语义**：手动上滑距 live 边超 1.5 屏即 detach——越过窗口上沿的 live 帧跳过合并，底部显示「跳到最新」横条；滚回底部触发区按 `after` 游标逐页追赶（`loadNewer`），`has_more` 收敛即 reattach 并以增量刷新闭合抓取竞态；「跳到最新」与 detached 态下发消息均走**全新最新页加载**（v0.32 增量刷新最多追 3 页，闭合不了任意深度的 detach 缺口）；（重）加载期 DOM 收缩引发的 scrollTop 钳制回波被识别抑制，不会落地瞬间误 detach；内容增长（原地看流式输出）不触发 detach（按滚动方向判定）。③**流式批刷**：message/block 总线帧先并入按 id 键控的暂存 Map，100ms 一批落入响应式状态（同 id 多次更新一批只落一次；用户本人发送回显仍即时刷新），timeline 重建/缓存回写/markdown 重渲染频次随之封顶；mermaid 维持 500ms 节流，扫描范围被窗口天然限定。
> v0.39 变更：**§8.4 阶段 B 落地 + 插件管理面定稿**——①前端资产管道实现：RPC `gateway:_:assets:push` 支持 one-shot 与三段式 chunked（`begin`/`file`/`commit`，超帧文件以 `append:true` 分片续传），资产 id 绑定调用方 origin（插件只能发布自己的 bundle）；内容寻址库存 `<data>/plugin-assets/<id>/<hash>/`（保留最近 3 代、`entry.json` sidecar、启动时从磁盘重建），gateway 同源 serve `/plugins/<id>/assets/<hash>/<file>`（immutable 缓存）；全量映射发 `plugins:_:assets` mailbox；`gateway:_:assets:remove {id}` 删除资产。②shell 动态加载：`index.html` 静态 import map 把 `vue`/`pinia` 钉到稳定 vendor entry（`src/externals/*.ts`，与 app bundle 同一次 Rollup 构建、共享 chunk = 同一单例）；loader 订阅 assets mailbox 对账：新 id `import(url)`、hash 变即热重载（先 deactivate 再 import 新 URL，无页面刷新）、条目消失即逻辑卸载（注销组件/Dock provider，已开 pane 回落 unknown-type placeholder）；import 失败按 hash 冷却 30s。shell 额外识别伴随样式表：assets 文件列表含 `frontend.css` 时 import 前自动注入 `<link>`、卸载时移除（插件构建用 Vite library mode + `cssCodeSplit:false`）。③**插件管理 = supervisor 扩展 + 默认核心前端插件 `plugin-manager`**（singleton pane，§8.9 版式）：RPC `supervisor:_:list/upsert/delete/start/stop`；registry entry 增加 `command`（自定义启动命令行，相对路径相对插件目录解析；`--kernel-ws` 恒追加）、`name`、`autostart`（**默认 false，手动启动**）；失败策略定为**连续崩溃重试 3 次后转 `broken` 待手动启动**，稳定运行超过 60s 重置计数（旧 60s 窗口内 5 次熔断语义废弃）；delete 顺带 `assets:remove` 完成前端热卸载。④manifest 展示标准：hello manifest 可选 `name`/`icon`（bootstrap-icons class）/`description`，经 `plugins:_:list` 原文透传（Raw passthrough，无协议变更），供管理面板与 shell placeholder 使用。⑤SDK：`sdk/go` `busclient.PushAssets`、`sdk/python` `push_assets`（+ `Plugin.push_assets`）、`sdk/ts` `plugin.ts`（`definePlugin` + ctx/Dock/PaneChrome 类型，与 shell 结构化兼容）；inbox-RPC 回应助手（`Object`/`Cancelled`/`Respond`/`RespondError`）下沉到 `sdk/go/busclient`（`internal/plugins/pluginrpc` 变为同名委托），外部 Go 插件不再依赖 internal 包。开发者手册见 `docs/plugin-development.md`。
> v0.38 变更：**RPC no_route fail-fast + 丢帧可追查（§5.3）**——broker 对零订阅者的请求帧（payload 带 `_reply_to` + `_corr`）立即合成 `no_route` 错误响应回 `_reply_to`，调用方秒级失败（此前干等 30s 客户端超时，重启竞态下 blocks:list 等 RPC 必然中招）；普通事件零订阅者仍静默丢弃。慢消费者队列丢弃带 `_corr` 的帧逐条 WARN（带 corr）。inbox 约定本身不变，broker 仍无 RPC 路由子系统。
> v0.37 变更：**ACP 权限请求自动批准 + 一次性新会话开关 + 构建并重启**——①viewer 的 ACP 客户端（`internal/acp`）现在应答 agent→client 请求：`session/request_permission` 一律自动批准（优先选 `allow_always`，否则第一个 allow 类选项；viewer 无审批 UI，用户裁决为全部放行），其它未实现方法立即回 `-32601` 避免 agent 干等超时；②`chat:_:dispatch` 增加一次性字段 `force_new_session`（A.7）：该消息的所有选中 role 跳过内存 runtime 复用与 `role_sessions` 恢复，强制新建 agent session（旧 session 常驻不回收），前端 composer 加一次性图标开关（发出后自动复位）；③gateway 增加 `POST /api/admin/build-restart`（C4）：后台运行 `web/build-release.sh`（构建期间服务不中断），成功才走 v0.34 优雅重启路径，失败只记日志（`/tmp/viewerd-build.log`）不动运行中的二进制；dock 设置菜单加「构建并重启」按钮（先等网关下线再等恢复后刷新页面）。
> v0.36 变更：**catalog 协议发现改按需触发（废除 v0.35 的 30 分钟周期刷新）**——`CatalogCache.StartLoop` 改 `StartOnce`：启动时一次性后台发现，无 ticker；chat 新增扇出 RPC `chat:_:agent-catalog-refresh`（并行调用各 agent 插件的 `<plugin>:_:catalog-refresh`，成功响应直接并入聚合 catalog，按 `chat:_:agent-catalog` 同构返回，失败插件保留旧值）；前端 chat-manager 的 Roles/Routes 面板打开时调用该 RPC——修改 provider/模型配置后重开面板即得最新清单。
> v0.34 变更：**gateway admin restart 定稿（C4）**——http-gateway 暴露 `POST /api/admin/restart`（单二进制优雅自重启）：spawn 同参数新进程（追加 `--wait-pid <self>`、Setsid 脱离、日志转 `/tmp/viewerd.log`）+ 500ms 后 SIGTERM 自关；关闭路径排空 running turns（≤10s）后退出，新进程等旧 pid 消失（≤30s）才 bind 端口——无交接缺口、无端口竞争；spawn 失败保持旧进程运行并返回 500。dev 单二进制由此获得与 deploy/supervisor 等价的开发重启路径。
> v0.33 变更：**仓库结构定稿（Go 主线落地）**——`next/`（Python 参考实现）与 `next-go/` 目录删除：Go 主线（`cmd/`、`internal/`、`web/`、`examples/`、`scripts/`）上移至仓库根，单一 Go module（`viewer`）自根构建；SDK 按语言归入 `sdk/`（`sdk/go` = protocol 帧类型 + busclient，`sdk/python` = Python BusClient/Plugin，`sdk/ts` = @viewer/bus-sdk）；前端在 `frontend/`。测试即规格：`scripts/smoke_*.py`（Python SDK 黑盒）+ `sdk/ts` vitest 直接跑 Go kernel binary（`VIEWER_KERNEL_BIN` 可覆盖）。
> v0.32 变更：**chat 前端会话缓存（A.7）**——ChatPane 卸载后已加载历史存模块级缓存（LRU 24 聊天；每聊天 messages ≤2000 / blocks ≤4000，超限丢最老半页并重置上翻游标）；重开聊天秒渲染缓存 + 只拉增量：`chats:list` include_messages 增加 `after`/`after_id`（复合游标 `(created_at, id)` **含边界**，升序返回 + `has_more`，边界行重拉以便前端用最终文本替换可能仍在流式的缓存副本），`blocks:list` 取缓存内最大 `occurred_at` 为 after；合并按 id 去重/替换（增量行严格更新），工作区/roles 同增量刷新，聊天删除时逐出缓存；重复打开无新消息 ≈ 16 KiB（chats 列表 + workspace + 空增量），已加载老页零流量。
> v0.31 变更：**chat 历史懒加载（A.7）**——对齐生产版"最新优先 + 向上翻页"：`chats:list` include_messages 支持 `before`/`before_id`/`limit`（复合游标 `(created_at, id)` 严格小于，返回 `has_more`），`blocks:list` 支持 `after`/`before` 时间窗 [after, before) ms（按已加载消息跨度分窗取块，零缺口零重复）；前端首屏只取最新一页 + 覆盖时间窗的 blocks 并滚到底，滚动到顶加载更早页（插入后按 DOM 高度差恢复滚动位置，顶部显示加载/尽头指示），激活/聊天变更改 merge-refresh 不重置分页。
> v0.30 变更：**chat 消息时间线渲染**（A.7）——blocks 数据面上总线（RPC `chat:_:blocks:list` + 事件 `chat:{id}:block`），前端一 turn 一盒、文本段 markdown（KaTeX/hljs 行号/mermaid）+ 工具活动折叠行严格按时间交错、盒顶 info 条，样式经 `--markdown-*`/`--syntax-*` CSS 变量主题可定制。
> v0.28 变更：**viewer.voice 插件契约定稿**（A.8）——语音输入走总线：RPC `voice:_:start`/`cancel` + publish `voice:{rec}:chunk`（base64 音频）/`voice:{rec}:stop` + 事件 `voice:{rec}:event`（ready/processing/partial/committed/final/error）；后端插件只做外部 voice-service 的 WS relay（C1 `plugins.viewer-voice.*` 注入 service_ws/model/language，内嵌 ASR 后端不移植）；前端新增无 pane 的 `voice` 插件（voiceStore + VoiceInputButton 移植自生产版），chat composer 直接引用。
> v0.27 变更：**dock overlay 展开 + 设置入口 + 管理面板版式统一**——①dock hover 展开改为 overlay（右侧 workspace 不被压缩 reflow），悬停延迟可配（默认 500ms，localStorage 持久化）；②dock 底部总线连接指示移除，原位换设置按钮；③管理面板统一 master-detail 版式（§8.9）：左窄 list 只显名字 + 固定新建按钮，删除/pin 等动作收进右栏 configuration；④路由编辑器改版：候选每行一条、agent/provider/model 为可点击文本（非 select 下拉样式）、候选间分割线中央"+"插入、拖拽排序取代上下移按钮、内嵌 parameters 框移除改为右栏底部整体 JSON 预览。
> v0.26 变更：**dock 自动展开**——默认纯图标窄条，hover 持续 ≥500ms 展开显示每个条目名字，移出即收回；无开关、不持久化（§8.8）。
> v0.25 变更：**pane chrome 注册机制**——移植老版 paneToolbar：插件经 ctx 注册 title/status/actions/controls，由 shell 的 pane title bar 统一渲染，插件不再自渲染标题栏；chat dock 实例列表收窄为 pinned ∪ 已开（§8.8）。
> v0.24 变更：**chat 体验与 shell 语义定稿**——①agent 契约加 `turn_id` 贯穿（`start`/`prompt` 携带、`event`/`turn-ended` echo，chat 按 turn_id 解复用，删 session→turn 映射）；②idle reap 否决（agent 子进程常驻不自动回收，用户随时重开网页须看到原状）；③shell 两条行为定稿（§8.7）：`openInstance` 不再覆盖已占用 pane（已开→聚焦；有空 pane→用之；否则自动 split，默认垂直）；dock singleton 条目引入 **pin**（pinned 常驻，可切换）；④chat 前端拆为 `chat`（ChatPane + 实例 dock 列表）与 `chat-manager`（singleton 管理面板：聊天/Roles/路由三 tab）两个前端插件，后端 `viewer.chat` 单插件不变；⑤roles/routing policies 从 C1 迁入 chat 插件 DB（领域数据归 source-of-truth 插件），C1 只留插件级配置（agents 映射/LLM router/预算）。
> v0.23 变更：**agent 实现拆为独立 headless 插件族**——`viewer.agent-hermes`（ACP）/ `viewer.agent-codex`（app-server）/ `viewer.agent-opencode`（ACP，新建）为无 UI 单实例服务插件，统一总线契约：RPC `start`（`target={agent,provider,model,parameters}` opaque 透传 + cwd + session_id?）/ `prompt`（立即 ack，turn 异步）/ `cancel`；事件 `event`（seq + kind + raw_json + 已解析 block 同帧）/ `turn-ended`；retained mailbox `catalog` 公布 agent-provider-model 清单。chat 瘦身为纯编排（roles/routing/relay/DB/summaries），经 C1 `plugins.viewer-chat.agents` 映射发现 agent 插件并聚合 catalog；**profile = routing policy**（既有模型不造新概念）：role 挂 policy，candidates = 有序三元组参数包，turn 开始按序解析首个 enabled 且在线者，`auto_failover` 接回失败按序尝试语义；`role.provider/model` 降为迁移输入。opencode 由"不实现"（v0.22）转为新建（ACP 第二租户）。
> v0.22 变更：**chat 数据面与 provider 面定稿**——①原始事件全量保留：ACP/codex 两个 driver 的每条 session update 原文落 `turn_events`（append-only，per-turn seq），解析结果单独存 `message_blocks`（归一化 kind：agent_text/thinking/tool_call/tool_result/file_change/command/other），`messages` 表仍是用户可见文本视图；②接力定案：插件内顺序执行即最终形态，worker 队列/lease/failover 永久废弃；③codex provider 仅 app-server（原生协议库 `internal/codexserver/`），旧 codex-acp 路径不移植；④历史迁移把生产版 `super_workspace_messages.raw_json` 幂等迁入 `turn_events`。
> v0.21 变更：**file-service 增加目录列表能力**——新增 RPC `file:_:list`：输入 `{path}`，输出 `{path, entries[]}`，entry 字段对齐生产版 FileEntry（name/path/type(file\|directory\|symlink\|other)/size/mtime/mime/is_dir/is_symlink/link_target），目录优先 + name 字典序排序，一次性全量返回不分页，隐藏文件过滤归 file-service 插件配置。用途：viewer.files 文件树（A.5）的唯一取数通道。
> v0.20 变更：**分发形态定稿**——核心集（内核 + core plugins + 前端）用 **Go** 实现为**单一静态二进制**（前端经 `go:embed` 内嵌），第三方/外挂插件仍以独立进程连总线、语言无关（松耦合不变）；**数据库访问一律使用 ORM**（Go 侧定 GORM + 纯 Go SQLite 驱动 modernc.org/sqlite，保持 CGO 关闭与交叉编译能力），禁止裸 SQL；现有 Python 栈（`next/`）转为协议参考实现，`next-go/` 为新主线（§17）。
> v0.3 变更：插件 I/O 改为 **slots/emits 固定契约**，bindings 只存 slot→source 映射（删除 action）；**内核纯化为消息系统**，config/instance store/file/gateway 降为 core plugins；传输层定为 **WebSocket 单一栈**。
> v0.4 变更：§8 扩写为完整的**前端插件机制**（四层结构、instance 挂载流程、两阶段加载：build-time 懒加载 → 运行时 ESM + import map）；前端加载问题从待决议中勾掉。
> v0.5 变更：新增 **§14 插件包格式与开发流程**（目录包、双 SDK、external 加载、standalone attach 调试模式）；后续章节顺延。
> v0.6 变更：**动态注册定稿**——后端注册 = `hello` 握手；前端 = 事件驱动运行时加载（§8.6）：订阅 `plugins:list` mailbox → dynamic import → activate。
> v0.7 变更：**hello 内联完整 manifest**；前端资产改走**内容寻址资产库**（注册时复制/上传，shell 只认 gateway 同源 URL）；远程插件路径预留（§14.6）。
> v0.8 变更：**前端资产统一走 WS push**：所有插件 hello 后经总线 RPC push bundle 给 gateway（本地/远程同一机制，gateway 不再读插件目录）；内核只路由；资产是 §6.2 by-reference 原则的刻意例外。
> v0.9 变更：新增**附录 A 现状功能清单与插件映射**——全部 29 个后端模块、53 条路由、10 个 viewer、6 个 sidebar 面板逐一归档到具体插件，含 slots/emits 候选与迁移要点。
> v0.10 变更：新增 **bus-inspector 调试插件**（附录 A.10）与 broker **monitor 订阅**原语（§5.3）；排期提前至 Phase 2。
> v0.11 变更：**订阅完全开放**（删除 monitor 特权与 capability 声明）——任何插件可订阅任意 channel 含 RPC 帧与 `>` 全量，无权限层；框架不管插件依赖（作者声明、用户安装）；内核发布插件生命周期事件；broker 定位明确为 **NATS Core + replay window**。
> v0.12 变更：**砍掉 broker 事件历史**（replay window 引入即废）——broker 只保留 mailbox 最新值；历史归属 source-of-truth 插件（chat DB / terminal PTY ring / bus-inspector ring）；重连重开走 §8.3 "RPC 快照 + live delta"；定位修正为 **NATS Core + retained mailbox**。
> v0.13 变更：**instance config 更名 instance state**（状态驱动行为，与 C1 全局 configuration 解歧义）；**插件后端语言无关化**——启动 ABI 定为固定 cmdline 契约（可执行 `backend/run --kernel-ws ...`），manifest 删 `process.command`，Python SDK 降为便利而非必需。
> v0.14 变更：**runtime instance 双模式**（manifest `instancing: shared | per-instance`，chat 选 per-instance——**每 chat 一个进程**，worker 概念删除）；状态改**四层**（manifest / plugin config / instance state / view state）；启动 ABI 加 `--instance-id` + 恢复契约；§16-4（内核重启→存活重连）、§16-9（状态清理由插件负责）敲定。
> v0.15 变更：**instancing 双模式从框架删除**（v0.14 引入即废）——进程↔instance 映射下沉为插件内部实现；manifest 删 `instancing` 字段、ABI 回到单参数；supervisor 每插件只拉起一个 `backend/run`；插件可自行 spawn 子进程各自 hello（可选 `instance_id` 信息字段）；instance 唯一性/选举/恢复均为插件侧模式，框架零介入。
> v0.16 变更：**supervisor 下放为 core plugin**（`viewer.supervisor`/C0，内核只剩 broker + 连接注册表 + 唯一 autostart）；**RPC 定为 pub/sub 之上的 inbox 约定**（broker 无 RPC 路由子系统，帧类型收敛为 5 种）；§16-3（错误/超时/cancel 全是约定层）、§16-12（管理 RPC 归 C0）敲定。

> v0.17 变更：**Event vs State 发布准则定稿**（§5.6）——state（当前事实）走 mailbox `set` **完整自包含值**（replace 语义，broker 删除 delta 合并），消费者订阅即得、永不需为此发 RPC；event（追加流）走普通 publish 无留存，历史一律走生产者 source of truth + **显式分页 RPC 快照**。

> v0.18 变更：**协议三件套定稿**——channel 语法（§5.2：冒号分隔、前三层固定 `plugin:instance:message`、`*` 单字段通配 + 前缀隐式全匹配 + `>` 全量）；payload **partial 校验**（envelope/hello 等元信息强校验，payload 本体任意 JSON 不校验）；版本策略定为**不向后兼容**（严格相等 + 一次性迁移，§16-13）。§16-1/16-2/16-13 敲定，16-11（多机）暂缓。

> v0.19 变更：**Phase 0 开工**——§16 已敲定条目全部移出待决议清单（剩 16-5/16-6/16-10 + 16-11 暂缓）；新建 **`docs/plugin-protocol.md`**（线路级协议规范草案 v0.1，未冻结）：5 帧 schema、channel 匹配算法、mailbox 原子交接、RPC inbox 契约、close codes、交换时序图。

## 1. 背景与目标

- Viewer 演进为**微内核插件化 workbench**：
  - **内核 = 纯消息系统**：broker（publish 路由 + mailbox）+ 连接注册表 + 唯一 autostart（拉起 supervisor 插件）。不含任何功能逻辑与监督职能（§9）。
  - 一切功能都是**插件**，后端插件运行在**独立进程**；config store、instance store、file service、HTTP gateway 等基础能力也是插件（core plugins，必启）。
  - 所有交互——插件间、插件与内核服务、前端与后端——**全部经过同一条消息总线、同一种传输（WebSocket）**。
- 远期愿景：用户所有项目搬进一个 page；系统同时是一套 **event-based 自动化系统**；保留多机通信的扩展路径。
- 非目标：多用户、权限体系、第三方不可信插件市场、**插件依赖管理**（插件间依赖由作者在插件文档声明、用户自行安装，框架零介入，§14.5）。

## 2. 参照系

| 参照系 | 学什么 |
|---|---|
| **Qt signals & slots** | 插件 I/O 模型：slot（固定 handler 的输入点）/ signal（固定输出点）在代码中声明，connect（= binding）是数据（§7） |
| **Node-RED** | 同上：port + wire；wire 可序列化、可视化 |
| **i3 / sway** | 微内核 + IPC 的 workbench 形态 |
| **NATS** | subject 层级、通配、request/reply 语义对照系；远期多机平移目标 |
| **DBus** | service/signal/method ≈ 我们的 RPC/event/mailbox |
| **VS Code** | contribution points + `activate(ctx)` |
| **Home Assistant** | states + events 双轨、trigger-condition-action 自动化 |

**信任模型**：插件均为自写、全信任。进程隔离的目的是存活期管理与架构统一性，不是安全沙箱。

## 3. 总体架构

```
┌── Kernel 进程（纯消息系统）─────────────────────┐
│  Broker: publish 路由 + mailbox(retained)       │
│  连接注册表: plugins:_:list + lifecycle 事件    │
│  唯一 autostart: 拉起 viewer.supervisor 进程     │
└───┬─────────────────────────────────────────────┘
    │ WebSocket，统一帧协议（§5/§6）
┌───┴──────────────────────────────────────────┐
│ Core plugins（必启，协议上与普通插件无异）      │
│  supervisor │ config-store │ instance-store   │
│  file-service │ http-gateway │ automation(后期)│
├───────────────────────────────────────────────┤
│ 功能插件（进程）：chat runtime │ terminal │ git │ …│
└───────────────────────────────────────────────┘
    http-gateway │ 一条 WebSocket（多路复用全部 channel）
┌───┴─────────────────────────────────────────────┐
│ 浏览器 display 层（本身是插件）                    │
│ 薄 bootstrap → layout 插件 + 各插件前端模块        │
│ 按 instance dispatch 消息到对应组件（§8）           │
└─────────────────────────────────────────────────┘
```

**消息流闭环示例（terminal）**：PTY 出字符 → terminal 插件从固定 emit 点 `publish terminal:3:output`(delta) → kernel 路由 → gateway（代浏览器订阅）→ WS → 前端 dispatch 到 instance 组件。前端输入反向走 RPC：`request terminal:3:input` → kernel → terminal 插件固定 slot handler。

## 4. Message System：内核自建 broker

协议语义对齐 NATS（subject 层级 + 通配 + request/reply），保留远期平移能力。现在不引入外部 MQ：单用户 localhost 下 asyncio broker 是几百行，envelope 护栏（§5.4）完全自控。

broker 形态概括为 **NATS Core + retained mailbox**：语义对齐 NATS Core（其本身无状态），加一个 NATS Core 没有的 retained mailbox（每 channel 仅存**最新值**）。**broker 不保存事件历史**：mailbox 只有最新一条，event 纯瞬态。历史一律归属 source-of-truth 插件（chat → 插件 DB、terminal → PTY ring buffer、调试 → bus-inspector ring）；断连重开按 §5.6 准则重同步：state 重订阅 mailbox 即得当前值，历史走显式分页 RPC 快照 + live event。NATS JetStream 级别的持久流不需要。

两个一等原则：

- **订阅完全开放**（§5.3）：任何插件可订阅任意 channel pattern，无权限层；跨插件联动是一等用法。
- **生命周期事件上总线**：内核发布 `plugins:{id}:lifecycle`（activated / deactivated / crashed / restarted；instance 段即插件 id）与 `plugins:_:list` mailbox；gateway 等插件也发布自己的激活事件——统计、记录、user feedback 等消费方随意挂。

## 5. 消息协议

### 5.1 三个原语

| 原语 | 语义 | 用途 |
|---|---|---|
| **Event**（pub/sub） | 瞬态，"发生了一件事" | 触发器；`chat:42:turn-completed`、`terminal:3:output` |
| **Mailbox**（retained state） | 驻留"当前值"，新订阅者立即收到 | `chat:_:active`、`terminal:3:status` |
| **RPC**（request/reply） | id 关联的请求/响应——**pub/sub 之上的 inbox 约定，非 broker 机制**（§5.3） | 命令式调用、服务查询（`config:_:get` 等）、前端输入 |

### 5.2 Channel 与 envelope

```
channel:   plugin:instance:message[:group...]
payload:   一律 JSON
envelope:  { channel, value, ts, origin: {plugin, instance}, trace_id, depth }
```

- **固定三层**：field 1 = plugin 名，field 2 = instance 名，field 3 = message 名；第四层起插件内部自由 grouping（如 `gateway:_:assets:push`）。无 instance 概念的插件级 channel 用保留实例名 `_`（`plugins:_:list`、`chat:_:active`）；`_` 前缀为框架保留命名空间（`_inbox:*` = RPC 回复通道）。
- **通配匹配**：`*` = 单字段通配，可出现在任意层（`chat:*:status`）；pattern 字段数少于 channel 字段数时，**未指定的尾部字段默认全匹配**（前缀规则——`chat:42` 即该 instance 下的全部消息）；`>` = 匹配总线所有流量（零字段前缀的显式写法，bus-inspector 用）。
- **校验（partial）**：envelope 与 hello（内联 manifest）等协议元信息**强校验**（Pydantic / JSON Schema 皆可，实现自定）；payload 本体 = 任意 JSON **不校验**——slot/emit 声明的 payload 类型为标注性（文档与工具用途），不做运行时强校验。

### 5.3 帧类型

`hello`（插件握手：**内联完整 manifest**、协议版本——**严格相等，不向后兼容**（§16-13）、`managed` 标志、可选 `instance_id` 信息字段——插件 spawn 的子进程标识自己属于哪个 instance，§9）/ `publish` / `set`（mailbox 写）/ `subscribe` / `unsubscribe`（通配）——**仅 5 种**。**心跳复用 WebSocket 内建 ping/pong**（§6）。

**RPC = inbox 约定（broker 无 RPC 路由子系统）**：调用方生成一次性 reply channel `_inbox:{conn}:{corr}` 并订阅 → 请求作为普通 `publish` 发到目标 channel（payload 带 `reply_to` + corr）→ 被叫方把响应作为普通 `publish` 发到 `reply_to` → 调用方按 corr 匹配。超时由调用方 SDK 处理（默认 30s 可配）；取消 = 向目标 channel 发一条带 corr 的取消消息（被叫方自行决定是否响应）；错误分类 = 响应 payload 里的约定字段。SDK 的 `ctx.request()` 封装这全套——`request`/`response`/`error` 不是帧类型。**唯一 broker 介入点（v0.38）**：请求帧（payload 带 `_reply_to` + `_corr`）发布时零订阅者，broker 立即合成 `{ok:false, error:{code:"no_route"}, _corr}` 响应发回 `_reply_to`（fail-fast 兜底重启竞态，非路由——普通事件零订阅者仍静默丢弃）；慢消费者队列丢弃带 `_corr` 的帧时逐条 WARN（带 corr，此前只发 slow_consumer 通知、丢帧不可追查）。

> hello 必须内联完整 manifest 而非路径引用：standalone attach（§14.4）与远程插件（§14.6）场景下内核一侧没有插件的 plugin.json 文件；supervised 插件同样内联，保证注册路径只有一条。manifest 不含启动命令——入口是约定的可执行 `backend/run`（启动 ABI 见 §14.3）。

**订阅完全开放**：任何插件可订阅任意 channel pattern（含 `>` 全量通配），可见总线上所有流量——含其他插件的 event / mailbox 与 RPC 流量（inbox 约定的 publish，同样可见）。**无权限层、无 capability 声明**（localhost 全信任模型，§1）。防回声由消费者自行处理（如 bus-inspector 客户端过滤自身 origin）。**跨插件联动是一等用法**：插件 A 订阅插件 B 的事件/mailbox 即完成联动。订阅了没人发是正常状态；RPC 目标零订阅者由 broker 立即返回 `no_route`，已有订阅者但不响应则由调用方 SDK 超时。

### 5.4 自动化三护栏

1. **死循环防护**：`trace_id` + `depth`，同 trace 传播超上限（默认 8）丢弃并告警。
2. **origin 标记**：每条事件带 `{plugin, instance}` 来源。
3. **回放风暴**：订阅默认只给当前值（BehaviorSubject 语义）；event 无历史可言，不存在 replay。

### 5.5 Retention 与背压

mailbox 只存**当前值**（无 ring、无历史）；`set` 语义为**整体替换**——producer 每次必须发**完整自包含值**，broker 只做 replace，不做 delta 合并、不做字段级 patch；慢消费者超队列上限丢弃并通知。

### 5.6 Event vs State 发布准则

每条总线消息必须先归类，两类语义不同、取数路径不同：

| | **State（当前事实）** | **Event（追加流）** |
|---|---|---|
| 定义 | 有身份、会被覆盖的"现在是什么"：instance status（idle/running/finished）、online 数、cwd、配置当前值 | 瞬态、只追加的"发生了什么"：chat 新消息、terminal 输出、turn 进度 |
| 发布方式 | mailbox `set` **完整值**（replace） | 普通 `publish`，broker 不留存 |
| 迟到订阅者 | 订阅即得当前值 + 后续完整替换，**永远不需要为此发 RPC** | 无当前值可言 |
| 要历史 | 无历史概念（旧值即被覆盖） | 走生产者的 source of truth（插件 DB / PTY ring），**显式分页 RPC 快照**（如 `before_id` + `limit`），之后收 live event |
| 判别 | 迟到者问"**现在是什么**" → State | 迟到者问"**发生了什么**" → Event |

**禁止**：mailbox 发 partial/delta（破坏自包含，broker 无合并逻辑可依赖）；event payload 依赖上一条才能解读（每条 event 必须独立可解）；消费者"读上一条总线消息"式的隐式取数（要历史必须走显式 RPC 快照）。

## 6. 传输层：WebSocket 单一栈

**决策：plugin↔kernel、gateway↔kernel、browser↔gateway 全部使用 WebSocket。**

| 候选 | 否决/采纳理由 |
|---|---|
| stdio | 仅限内核拉起的 1:1 子进程、不可重连、无远程——只留给 ACP 等外部协议的插件内部消化 |
| UDS/TCP + JSONL | 需自做 stream→帧分包；UDS 无多机路径；TCP 多机可用但与浏览器栈不统一 |
| HTTP | 无推送、逐次握手开销——仅保留为 gateway 的 by-reference 数据面（§6.2） |
| **WebSocket** ✅ | 消息帧天然带边界（免分包）；wss+TLS 即多机路径；浏览器原生（本来就必须用）；ping/pong 内建做连接存活检测（lifecycle 事件来源）；TCP 背压内建；Python/JS 库成熟 |

二进制效率不足时升级 MessagePack over WS binary frame，协议语义不变。

### 6.1 前端只剩一条 WebSocket

现状（SSE + 每 terminal 一条 WS + voice WS）收编为**一条多路复用 WS**。gateway 是协议翻译器：浏览器帧 ↔ 内核帧。

### 6.2 控制面走消息，数据面走引用

小 payload（delta、状态、事件）→ 总线；大字节（文件内容、PDF、图片、下载）→ 消息只带引用（path + token），gateway 用 HTTP 流式吐字节。禁止 base64 文件过总线。

落地现状（v0.87）：文件图片预览——file-service 签 HMAC 短效 ticket（`file:_:ticket`/`file:_:ticket:resolve`），gateway `GET /api/files/raw` 解析后 `http.ServeContent` 流式吐字节；`file:_:read` 内联回复硬上限 = 内核帧上限（超限回 `too_large`）。

上传数据面（v1.06）：控制面 `file:_:upload:ticket {dir,name,overwrite}` 只签发独立 upload ticket，文件内容不经过总线；浏览器以原始 `File` body `POST /api/files/upload?ticket=`。ticket 绑定绝对目标路径和 overwrite policy，与 read ticket 使用不同密钥和 resolve RPC。网关流式写同目录临时文件，成功 close/sync 后原子发布；无覆盖使用 `renameat2(RENAME_NOREPLACE)`，显式覆盖才允许 `os.Rename`。申请时的冲突检查只用于提前反馈，最终发布仍须防竞态；所有失败路径删除临时文件，不留 partial target。

**刻意例外：插件前端 bundle**。所有插件 hello 后经总线 RPC（`gateway:_:assets:push`）把 bundle 字节（base64，通常几 MB，每次注册一次）push 给 gateway——本地/远程统一一套机制（§14.3），这是该例外的全部理由。broker 对资产 RPC 放宽帧上限（如 64MB；注意 `websockets` 库默认 `max_size=1MB` 需调），普通流量保持小上限。

## 7. 插件 I/O 契约：slots / emits / bindings

### 7.1 固定契约（代码写死）

插件在 manifest + 代码中固定声明：

- **slots**：输入点。每个 slot 有名字、payload 类型、对应的**固定 handler 函数**。事件到达 slot → 调用该函数，不可配置。
- **emits**：输出点。固定 channel（可按 instance id 参数化，如 `terminal:{id}:output`）+ payload 类型 + 固定发送位置。

### 7.2 bindings（instance state 里的数据）

**Instance state**（instance 级持久化状态，重开恢复）：同一插件代码 + 同一 slot，不同 instance state → 不同 behavior——状态驱动行为。命名刻意避开 configuration：**configuration 专指插件级配置**（C1 管，改动影响全部 instance，如 chat 插件的 roles/agents 列表），instance state 是单个实例的持久化状态（C2/插件 DB 管，如某 chat 的 roles、cwd、session ids）；bindings 存在 instance state 里。

**状态四层**：manifest（code，静态）/ **plugin config**（插件级，C1）/ **instance state**（instance 级，C2 + 插件 DB）/ view state（前端瞬时，F6）。

**只存 slot → source channel 的映射**，不含 action：

```json
{ "bindings": { "cwd": "chat:cwd-changed" } }
```

**CWD 示例**：chat 插件的固定 emit 点在被激活时发出 CWD 事件；fs-tree 插件声明 `cwd` slot（固定 handler `setCwd()`）；binding 把 slot 接到该 source → 事件到达 → `setCwd()` 被调用。

### 7.3 可选行为

某 slot 若允许多种行为，则代码中预定义 A/B/C 处理分支，instance state 选择其一；代码本身不变。

### 7.4 类型校验

slot/emits 声明 payload 类型；hello 握手与 binding 物化时校验 source 与 slot 类型匹配，不匹配拒绝并告警。（payload 本体不校验——partial 校验见 §5.2。）

### 7.5 自动化

自动化引擎是一个 core plugin：规则 = 它的 instance state，格式同为 slot binding（source → 引擎的 trigger slot）；condition/action 逻辑在引擎内部固定实现。

## 8. View / 前端插件机制

### 8.1 基本原则

- **plugin view = 前端 JS 模块 + 后端 runtime 进程**。总线上传组件的 state / props / delta / event。
- **渲染只在浏览器**；后端（含内核）不产生 HTML。前端无进程隔离。
- **不用 iframe 做插件容器**（破坏布局拖拽/主题/跨插件交互），不用 div 里手动跑 DOM——用 Vue 组件实例作为多实例隔离容器。iframe 仅保留给外部项目页面和不可信 HTML（HtmlViewer 模式）。
- http-gateway 插件化不影响前端加载：gateway 的职责就是 serve 前端静态资源；浏览器拿到资源后的插件组装是浏览器内部事务。

### 8.2 浏览器内四层

```
① Bootstrap（极薄静态页）：连单条 WS → 拉 manifest → 加载 layout 插件 → 启动 plugin runtime
② Display Shell（plugin runtime）：registries（组件/sidebar/commands/设置页）+ ctx 工厂 + 消息 dispatch
③ Layout 插件（可替换）：递归 split；pane node = instance {type, instanceId, state}
④ 插件前端模块：每个插件一个目录，导出 activate(ctx)
```

### 8.3 Instance 挂载生命周期

1. Layout 渲染 pane node `{type, instanceId}`；
2. Shell 通用 `PluginPaneHost` 查组件注册表 → lazy loader → `defineAsyncComponent` 挂载；
3. 注入 instance 作用域 ctx：`{bus, instanceState, layout, storage, render, input, instanceId}`；
4. `activate`：物化 bindings（slot→source 翻译成 `bus.watch`）+ 按 §5.6 分两类取数——state 订阅 mailbox 即得当前值；需要历史时 RPC 拉显式分页快照 + 之后收 live event——然后渲染；
5. **消息 dispatch**：gateway 推来的消息由 shell bus client 按 channel 路由到该 instance 的 slot handler；
6. pane 关闭：ctx 记录的所有订阅/定时器**自动注销**，插件不写清理代码也不泄漏。

同一 `type` 可挂 N 个 pane，Vue 组件实例 + 各自 ctx 作用域天然隔离——"plugin 是 class，pane 是 instance"的前端实现。

### 8.4 插件代码加载：两阶段

- **阶段 A（当前）**：插件在 repo 内 `frontend/src/plugins/<id>/index.ts`，Vite `import.meta.glob` 自动发现 + code-split 独立 chunk，首次用到才 `import()` 下载。一次 build 全出、类型检查完整、Vue/Pinia 天然单例。
- **阶段 B（外部插件，机制见 §14）**：插件以 Vite library mode 构建为独立 ESM bundle，gateway 在 `/plugins/<id>/assets/` serve；shell 注入 **import map** 把 `vue`/`pinia` 等共享依赖钉成 shell 单例（双 Vue 拷贝 = 响应式损坏，这是阶段 B 的核心坑），再 `import(url)` 加载，走同一 `activate(ctx)` 入口。阶段 A 插件目录原样平移，接口不变。
- **否决**：Module Federation（过重，阶段 B 用 import map 即可）；iframe 插件容器（见 §8.1）。

### 8.5 简单插件的 JSON 声明式渲染

后期可选捷径，非主路径。

### 8.6 动态注册与运行时加载

**后端注册 = `hello` 握手**：插件进程连上内核 WS → 发 `hello`（manifest、版本、slots/emits/channel 前缀）→ 内核校验登记、开始路由；断开 = 注销。内核 config 的插件列表只是自动发现的路径清单，真正的注册永远发生在运行时。

**前端注册 = 事件驱动运行时加载**（无需刷新页面）：

```
① 内核维护 mailbox: plugins:_:list（全部插件的 manifest/状态）
② Shell 自 bootstrap 订阅该 mailbox
③ 新插件 hello 成功 → mailbox 变化 → Shell：
   1. 取 bundle URL /plugins/<id>/assets/<hash>/frontend.js（gateway 同源）
   2. import(url)（原生 dynamic import）
   3. 拿到 definePlugin 模块 → activate(ctx)
   4. 注册 components/sidebar/commands/设置页进 shell registries
④ 此后该 type 的 pane 可挂载
```

**shell 只认 gateway 同源 URL，从不引用插件文件路径**；bundle 字节来自本地 dist 复制还是远程上传（§14.6），对 shell 不可见。

关键规则：

1. **import map 不随注册变化**：共享依赖（vue/pinia/SDK）bootstrap 时一次注入；插件 bundle 只 import 共享依赖 + 相对资产。
2. **热更新靠 URL hash**：`import()` 对同 URL 返回缓存模块；reload = `deactivate` 旧模块 → 以新 hash URL 重新 `import()` → `activate`。重新 build 后 URL 变化，天然 cache-bust。
3. **逻辑卸载，物理不卸载**：ES module 无法从浏览器真正移除；`deactivate` 注销订阅与 registry 条目、instance 组件 unmount 或转 placeholder，旧代码留内存无害，页面刷新自清。
3b. **入口 = 资产 ∩ 在线**（v0.55）：loader 同时订阅 `plugins:_:assets` 与 `plugins:_:list`，仅对两 mailbox 交集中的 id 提供 Dock 入口/加载 bundle；资产在而插件断线 = 无入口（资产持久化不代表存活，§14.3），插件重连后入口自动恢复。
4. **未知 type 的 pane**：插件未加载时 `PluginPaneHost` 显示 placeholder 并排队，插件注册后自动补挂。
5. **时序**：前端模块加载不等待后端 hello 完成；组件照常挂载，RPC 失败由 ctx 统一重试/"connecting"态；插件状态本身是 mailbox 数据，UI 直接绑定。
6. **插件自有设置统一入插件管理（v1.00）**：`definePlugin({name, settings})` 注册目录显示名和可选设置组件。内置插件在插件管理中默认启用但不套用外部进程控制；外部插件沿用 supervisor 生命周期。设置组件由 `PluginSettingsHost` 以 `<plugin>:settings` 独立 ctx 挂载，切换选择即 dispose；不得为单个插件在管理器中写设置特判。

静态与动态汇于一处：registries 只有一套，in-repo core plugins bootstrap 静态注册（build-time chunk），external plugins 走本节动态流程，插件作者无感知。

### 8.7 Dock 与 pane 打开语义（v1.32 修订）

- **`openInstance` 打开语义**：目标 instance 已开 → 聚焦所在 pane；当前 active pane 为空 → 用之；存在其他空 pane → 用第一个空 pane；都没有 → 自适应主次/横向等宽/纵向等高模式追加一个叶端 pane，自由模式对 active pane 自动 split（默认垂直即左右分）并放入。`openMode=replace` 仍显式允许替换 active 内容；默认 new 模式下任何已占用 pane 的内容不被静默替换。
- **Programmatic Shell（v1.11）**：前端在每个 bus 连接上订阅 `shell:<conn>:open`、`shell:<conn>:panes:list/focus/close/move`。open 直接走现有 instance adapter，pane 操作走同一批 shell helpers；回复只发到请求的 `_reply_to`。断线后旧 conn 订阅失效，重连先退订旧前缀再订阅新前缀；不保存离线请求、不跨浏览器寻找 pane。
- **浮动放回语义（v0.59）**：`dockFloating` 不顶替任何已占用 pane——平铺三模式在叶端追加一个新 tile 放入（末位 tile 为空则直接用之）；自由模式替换 active pane 的内容（geometry 由用户手工管理）。
- **四种 tiling mode**：`cascade` 每层根据该层实际矩形长边二等分（宽高相等时上下切），first pane 占根一半、其余在 second 区递归；`columns` 横向等宽；`rows` 纵向等高；`free` 直接渲染 binary split tree 并开放横/纵 split + ratio drag。模式选择存 `viewer.layout.mode.v1`。前三种只显示通用「新增 pane」，不允许手改由算法确定的 geometry。
- **完整工作区本地恢复（v1.26）**：`viewer.layout.workspace.v1` 保存 split tree、每个 tile/floating pane 的 `paneType + instanceId`、active pane、自由分割比例与浮动位置/尺寸/z-order；store 初始化先于插件激活，避免托管实例对账误删恢复记录。变更经 150ms 防抖写 localStorage，`pagehide` 强制补写。恢复时 epoch 归零、ID/z 计数器重建，比例和浮动尺寸按现有限制校正；缺失、损坏、重复节点/内容或 active 引用失效的快照整体回退为一个空 pane。未知插件 type 不按启动注册表过滤，沿用 `PluginPaneHost` placeholder 等待后续加载。布局/open mode 仍使用各自既有 key；快照不进入后端，不跨浏览器同步。
- **移动语义**：共享抬头的「向树根/向叶端」将 active pane 内容与 DFS tile 顺序的前/后相邻项交换，并把 active 跟随到新位置；连续操作即可置首/置末，四模式与模式切换保持同一顺序语义。
- **Dock 实例表现与行为归插件（v1.21，v1.28 分组摘要，v1.32 紧凑分段）**：`createDockProvider` 是唯一实例列表注册入口；`DockInstance` 声明 `id/label/icon/group/state`，可另声明 `open`、响应式 `meta` 与 `actions`。`DockInstanceGroup` 也可提供响应式分段 `meta`（文本、语义色调及可选悬停说明），shell 在分组右侧统一渲染，未提供时显示组内实例总数。shell 统一渲染 icon → name → 可选动态文字/按钮，缺省点击仍经统一 instance adapter 打开 `type:id`，提供 `open` 时执行插件行为。`provider.remove` 不再存在，unpin 等按钮全部由实例 action 提供。
- **Singleton 常驻由显式 item 决定**：未列入 `instances` 的 singleton 只出现在「＋」；列入 `main` 即固定显示。Decision Center 以普通 `main` item 常驻并显示 pending 数量，不再使用 Dock-foot `createDockActions`；后者仅用于语音控制等不代表插件实例的全局开关。
- **Dock 分区契约不变**：一个前端插件贡献一个 DockProvider（一个 dock 分区 + instances 列表）；一个插件可注册任意数量 pane 组件类型。需要第二个 dock 分区时由对应前端插件单独贡献，shell 契约零改动。
- **Task-first 分组导航（v1.12，v1.22 增补，v1.23 排序，v1.28 状态摘要，v1.32 紧凑数字）**：chat provider 分页取得全部 open Task 元数据，按 `chat_id` 组成弱分组；Task 标题是条目主文本，Chat 名称只显示在可折叠 group header。组内 running 优先，其后按 pinned、更新时间排序。group header 的「＋」经 `createForGroup(chat_id)` 在该 Chat 下创建并直接打开 Task；其他插件未声明 group 的实例仍按原平铺规则展示。`DockProvider.groups` 可声明没有实例也保留的弱分组；pinned Chat 始终声明分组，open Task 数为零时仍显示两个零计数并保留「＋」，unpinned Chat 仅在有 open Task 时声明分组。每个 Chat 的摘要按组内 Task 自身 `running` 标志分别统计 running 与 idle，不用 Chat 级 running 回退。摘要只显示纯数字，running 数字为绿色、idle 数字为普通文字颜色，不显示状态文字或分隔符；各数字保留状态说明 tooltip。分组行与普通实例行共用图标尺寸、字体、行高和间距。可见 Chat 分组严格使用 Chat 设置的持久化手动顺序；pin、updated_at 和 Task 活动不重排分组，新 Chat 追加到末尾。导航不得为条目加载消息历史。
- **紧凑 Dock 与 ended Task 续聊（v1.13）**：分组行和 Task 行采用紧凑行高，条目之间无额外 gap。composer 对 open/ended Task 均固定显示；ended Task 的普通人工发送显式携带 `reopen_ended=true`，后端先恢复 open 再执行同一 dispatch。旧 summary 文本保留但取消 final，下一次 end 重新生成 final summary。未显式携带该字段的调用不得隐式重开。
- **Chat 名称切换分组（v1.14，v1.26 持久化）**：分组默认全部折叠，不显示独立 chevron；点击 Chat 名称展开或折叠其 Tasks。展开的 group key 集合保存于浏览器本地 `viewer.dock.expandedGroups.v1`，刷新后恢复；空分组也保留其展开偏好。Dock hover 展开和新建菜单仍为会话瞬态，不持久化。
- **预览重启代际与独立 Composer（v1.15）**：独立二进制通过 `VIEWER_REPO_ROOT` 找到源码，release build 输出到当前 executable；手动预览启动时清除继承的 `INVOCATION_ID`。普通重启比较首页 `X-Viewer-Process`，确认新进程后才刷新。composer 是 Task 根 flex 布局中消息 section 的兄弟节点，不放入消息的 overflow 裁切容器。
- **Plain HTTP UUID（v1.16，v1.39 外部插件补齐）**：内置前端组件统一调用 `utils/randomUUID.ts`，外部插件调用 `@viewer/bus-sdk` 公开的 `uuidv4()`，均不得直接依赖仅安全上下文提供的 `crypto.randomUUID()`。回退仍生成 RFC 4122 UUID，保证局域网 HTTP 下 composer、文件实例、文件 watch、LLM 配置和 Browser pane 正常初始化。

### 8.8 Pane chrome 注册（v0.56 修订）

- **workspace 单一 title bar**：所有 tiled panes 共用 shell 顶部一条抬头（active pane 的图标 + 标题 + 状态 + 插件 actions/controls + layout selector + move/refresh/add-or-split/float/close）；tile 内不再重复占用标题高度，以 accent border 标 active。浮动 pane 因需 drag handle 而保留自己的标题栏。**插件禁止自渲染标题栏**；插件自定义标题/按钮一律走注册，注册 API 不变。
- **注册 API**：`ctx.setChrome({title?, status?, statusClass?, actions?, controls?})`，按 instance uid（`paneType:instanceId`）键控；ctx dispose 时自动清除。actions = `{id, title, icon?, label?, active?, variant?, run()}`；controls = `select`（options + onChange）或 `chips`（只读条目）——类型移植自老版 `stores/paneToolbar.ts`，语义不变。
- **标题回退**：未注册时 shell 沿用自动标题（provider title + instance 标识）。
- **dock 实例过滤（v1.12，v1.22 增补，v1.41 Browser 恢复入口）**：chat 显示全部 open Tasks 并按上述弱分组组织，ended Tasks 不进入 Dock；pinned Chat 的空分组不是 Task 实例，可以常驻并创建新 Task。文件仍只显示置顶实例，Browser 显示所有已打开 Page（包括没有 active watcher 的 Page），关闭 pane 后条目仍保留并可点击恢复，只有显式关闭 Page 才移除；运行中终端不占位。完整 Chat 设置仍在 插件管理 → 聊天，完整 open/ended Task 管理归独立 Tasks 页面。
- **dock 自动展开（v0.26 引入，v0.27 修订）**：dock 默认纯图标窄条；hover 持续超过阈值自动展开，每个条目显示名字（图标 + 文本）；指针移出即收回。**v0.27 修订两点**：①展开改 **overlay**——展开面板覆盖在 workspace 之上，dock 的 flex 占位不变，右侧 pane 布局不因展开/收回而 reflow；②悬停延迟**可配**（默认 500ms，0 = 立即），入口为 dock 底部设置按钮，值持久化于 localStorage（view state，F6）。

### 8.9 管理面板版式约定（v0.27 定稿）

- **统一 master-detail**：管理型面板（聊天设置的聊天/Roles/路由三个 tab、插件管理等）一律**左窄 list + 右 configuration** 两栏，各 tab 共用同一套版式与视觉风格。list 条目**只显示名字**——无图标/星标前缀、无路径、无摘要行；list 顶部或底部固定一个"新建"按钮。
- **动作归右栏**：除下一条定义的 Chat 排序控件外，list 条目上不放任何按钮；删除、pin 等破坏性或有副作用的动作一律在右栏 configuration 区（与保存并列）。
- **Chat 手动排序（v1.23）**：聊天设置的 Chat list 每项右侧提供紧凑「上移／下移」图标按钮，首项禁上移、末项禁下移；每次移动提交完整 `ordered_ids`，由 `chats:reorder` 在单个事务中更新持久化 `position`。成功后 Dock 可见分组采用相同顺序，失败恢复操作前列表。pin 只决定空 Chat 是否常驻，不参与排序。
- **dock 底部 = 设置入口**：总线连接状态指示从 dock 移除，原位为设置按钮（齿轮）；设置项含"悬停展开延迟（ms）"，持久化于 localStorage（view state，F6）。
- **路由编辑器**：policy 的 candidates 每候选一行；agent/provider/model 渲染为"浅色小 label + 可点击文本"（不使用 select 下拉箭头样式），点击文本弹出选项菜单；相邻候选间的分割线轻微高亮、中央置小"+"按钮 = 在该位置插入新候选（列表末尾同样有一条"+"分割线用于追加）；候选排序用**拖拽**（drag & drop），不设上下移按钮；候选行不再内嵌 parameters JSON 框——右栏最底部用一个等宽框展示当前 policy 的完整 JSON 预览（只读，随可视化编辑实时更新）。

### 8.10 插件主题集成（v0.80 基色派生）

- **持久化（v0.81）**：主题**定义**存服务端 instance-store（plugin `shell` / instance `themes`，整值 `{themes:[...]}`），跨浏览器/机器共享，`instance-store:shell:themes` mailbox 实时同步 + 重连全量对账（server wins）；**活跃主题 id 浏览器本地**（`viewer.theme.active.v1`），每设备可不同；`viewer.themes.v2` 仅作启动缓存与一次性种子源。
- **主题变量单源**：可见主题设置为 4 个基色（`--color-canvas` / `--color-surface` / `--color-text` / `--color-accent`）+ 1 个代码颜色（`overrides.codeAccent` → `--color-code`，缺省跟随 accent）；活动主题以 inline custom property 设置在 `.app-shell` 上。其余 `--color-*` / `--markdown-*` 默认值由基色派生，全部 `--syntax-*` 由代码颜色与文字色派生；暗色 scheme 不再持有固定语法色板。旧高级覆盖数据仅作兼容读取，可由重置/清空定制移除，不恢复高级颜色定制界面。插件渲染在 `.app-shell` 子树内，直接 `var(--color-*)` 即跟随活动主题与亮暗切换。
- **禁止重声明**：插件**不得**在自己的根元素上重新定义 `--color-*` 变量（会把活动主题覆盖回硬编码值，亮暗切换失效）；只允许引用。插件自有色板（如重要性分级色）应派生自主题变量（`color-mix`）或定义为插件私有变量名。
- **通用样式 class**（`styles.css`，scoped 在 `.app-shell` 下）：插件把 class 放到元素上即获得与 shell 一致的配色——
  - 底色：`.v-bg-canvas` / `.v-bg-surface` / `.v-bg-muted` / `.v-bg-raised`（同时设定匹配的前景色）
  - 文字：`.v-fg` / `.v-fg-muted` / `.v-fg-subtle` / `.v-fg-accent` / `.v-fg-success` / `.v-fg-warning` / `.v-fg-danger`
  - 标题：`.v-title`（正文色 + 粗体）
  - 容器：`.v-panel`（surface 底 + 1px 边框 + 圆角）
- **抬头变量**：pane 抬头配色独立于 surface 系（`--color-titlebar` / `--color-titlebar-text`），主题编辑器可纯色配置；插件自建顶栏（如 tab bar）应用 `var(--color-titlebar)` 与 shell 抬头一致。
- **硬编码颜色禁令**：插件样式表不出现字面 hex/rgb 颜色（状态色、徽标底色等一律 `color-mix(in srgb, var(--color-*) N%, transparent)` 派生），保证亮暗两套主题下都成立。

### 8.11 语音控制：Voice Actions（v0.49 对话化）

- **目标形态**：免手免屏盲操——Dock 底部耳机按钮 / Ctrl+Shift+M 开启**全局连续 loop**：听一句 → LLM 回复或执行并语音回读 → 自动回到听，直到说「退出语音」/「关闭语音」或再点按钮。控制权在 shell 全局层（voice-control 前端插件，随 shell activate 存活），pane 切换不丢控制权——v0.47 的 pane 级命令控制器废弃。
- **LLM 转发层**：core plugin `llm`（§10.2 C6）——RPC `llm:_:complete {messages, json_mode?, timeout_seconds?, model?, extra_body?} → {content, model}` 纯转发到 OpenAI 兼容端点；调用方插件不感知模型/端点/密钥。`extra_body`（v0.49）原样并入出站请求体，用于端点特定开关（如 `chat_template_kwargs.enable_thinking=false`）；严格端点可能拒为 400，由调用方按 `llm_error` 呈现。配置 = config-store `plugins.llm`（`active` 当前配置 `{endpoint, key, model, timeout_seconds, extra_body?}` + `profiles` 前端管理配置库，逐调用重读、改即生效；超时优先级：请求参数 > 配置 > 默认 60s；`active.extra_body`（v0.54）为该模型的默认请求字段，并入每次出站调用、调用方逐 key 覆盖）；设置 UI = 插件管理中的 llm 插件 `settings` 组件（v1.00 起，不再使用 singleton Dock pane）。启动时**一次性迁移** `plugins.viewer-chat.llm`→`plugins.llm.active`、`llm_profiles`→`profiles`（仅当目标为空）；chat 的 dispatch router / turn summary / voice speakable 全部改走此 RPC，`plugins.viewer-chat.llm*` 废弃。未配置时回 RPC error code `not_configured`，调用方据此给出口语化提示。HTTP facade 配置为 `plugins.llm.http {enabled,port,expose}`，由设置 pane 经 `llm:_:http:configure` 热更新，`llm:_:http:status` 返回 enabled/running/base_url/expose/last_error；`expose=false` 监听 `127.0.0.1`，true 监听 `0.0.0.0`，开放 `POST /v1/chat/completions`（透明转发并强制覆盖为 active model，支持 streaming）、`GET /v1/models` 与 `GET /health`。每个 completion 带 request ID 并结构化记录原始请求、实际转发、响应与耗时（返回记录限 4 MiB、Key 排除），供外部应用共享 active 切换与适配调试。
- **条目发现 = retained mailbox**：支持语音的插件 `Set("voice-catalog:_:<plugin>", {entries})`——mailbox 常驻最后值、新订阅者立即拿到全量，catalog 变化（聊天增删改）重发即推送；voice-control 订阅 `voice-catalog:_:*` 合并全局目录。相比「广播-应答」省掉 announce 协议与启动时序窗口，单一机制无特判。（v0.49 修复：两段名 `voice-catalog:<plugin>` 被 kernel `invalid_channel` 异步拒绝。）
- **条目形状**：`{id, plugin, kind: open_instance|action, title, keywords[], description, pane_type?, instance_id?, channel}`。`open_instance` 每实例一条（如每聊天 `open-chat:<id>`，keywords 含聊天名与 root basename），`action` 是实例内操作；`channel` 是该插件的执行入口 RPC。
- **对话链路（v0.49 重写）**：转写文本 → `voice-control:_:command {text}` → prompt = 系统规则 + 合并 catalog + 对话摘要 + 最近轮次 + 当前转写，调 `llm:_:complete`（json_mode + `extra_body` 关 thinking）→ 模型输出 `{"say","entry_id"}`（按语义容错转写噪声/中英混说，entry_id 校验回 catalog）：`entry_id=none` = 直接回答/闲聊，朗读 `say`；命中条目 → RPC 调 `entry.channel {entry_id, instance_id, text}` → 插件返回 `{ok, say, effects[]}`，朗读执行结果的 `say`；`kind=open_instance` 时 voice-control 自动追加 `open_instance` effect（插件不管前端）。**所有结果——含失败——都带 `say` 口语行由客户端朗读**，仅 payload 非法走 RPC 错误。
- **对话上下文与压缩（v0.49）**：voice-control 内存保存 per-session 历史（user/assistant 轮次；assistant 轮次按协议 JSON 存储，v0.51）+ running summary；摘要+历史字符数超预算（3000）时在下一次调用前把最旧轮次折叠进摘要（LLM 压缩 ≤200 字：至少折一半、仍超预算续折、恒保留最新 4 条；压缩失败直接丢弃最旧部分——降级上下文不得阻塞实时对话）；历史硬顶 40 条。`voice-control:_:enable` 切换（开/关）即重置会话，新会话从干净上下文开始；状态纯内存，重启即丢。
- **交互日志（v0.50）**：每轮交换与状态事件落内存 bounded ring（100 条）：交换记录转写、最终 say、LLM 原始输出、命中条目（id/title/channel）、effects、ok/fail、LLM/invoke 耗时、前端相位（command RPC 的 `phase` 字段）；事件记录开关会话（enable 切换重置上下文）、上下文折叠（成功/失败）、主动播报内容。retained mailbox `voice-control:_:log` 全量镜像（debug pane 订阅即 live，重开即见历史）；RPC `voice-control:_:log` 快照、`voice-control:_:log:clear` 清空。纯内存，重启即丢。
- **prompt 模板可配置（v0.50）**：系统模板与摘要模板从 config-store `plugins.voice-control` 逐调用重读（同 llm 插件 active 的即时生效契约），未配置/空值回退内置默认。占位符：系统模板 `{{catalog_section}}`（注入合并目录 JSON 或空目录说明），摘要模板 `{{summary}}`/`{{turns}}`。`voice-control:_:prompt {text?}` 为 debug pane 提供：生效模板、内置默认、当前会话摘要与历史、以及用示例转写实时渲染的完整 messages 列表。
- **effects 两类**：通用 `open_instance {pane_type, instance_id}`（voice-control 前端直接 `layout.openInstance`，chat 后端同步置 active 并发 `chat:_:active`）；插件私有（如 `start_dictation`）经 **retained mailbox** `voice-fx:<plugin>:<instance_id>` 交接目标 pane——带 nonce 时间戳去重 + 30s 过期（pane 刚挂载时 subscribe RPC 未就绪会丢普通 publish，mailbox 重放兜底；过期丢弃防页面重载重放旧帧）。pane 完成口述后 publish `voice-control:_:resume {type:"dictation_done"}`，loop 恢复听命令；60s 无应答兜底恢复。
- **chat 侧（v0.47 机制保留下沉）**：`chat:_:voice:invoke` 执行五动作（`open-chat:<id>` / `action:read-latest` / `action:dictate` / `action:stop` / `action:status`）；朗读改写（speakable）留在 chat 内部——read-latest 取最新 assistant 消息过 LLM 改写成口语摘要（去 hash/路径/代码块，≤3 句），失败回退去代码围栏 + 截断 200 字；口述 + 确认回路（TTS 念「说发送确认，说取消作废」，下一句本地匹配，3 次未匹配保留草稿退出）留在 chat pane 内。
- **入口**：Dock-foot 新增**全局动作扩展点** `createDockActions`（icon/title/active 为响应式 getter，任意插件可注册，渲染在 pin/设置按钮旁）；voice-control 的耳机 toggle 是第一个用户。composer 耳机按钮删除；Ctrl+Shift+M 提升为全局快捷键。voice-control 另挂 singleton Dock pane（v0.50）：日志 / Prompt / 功能目录三 tab 的调试面板。
- **主动播报（基本版）**：voice-control 订阅 `chat:_:turn`（全局 turn 生命周期 feed），loop 开启时 turn 完成自动念该聊天最新回复摘要（复用 chat 的 read-latest + speakable）；`stop_reason=error` 直接念「XX 的任务执行失败」（失败 turn 无新回复可读，不读陈旧消息），cancelled 静默。开关 = 前端 toggle 同步 `voice-control:_:enable {enabled}`；播报经 `voice-control:_:announce` 推前端，播放时暂停麦克风、播完恢复，防回声。
- **端点检测不变**（v0.47 结论保留）：不用带内关键词（无法区分命令与内容）；客户端静音端点检测（AnalyserNode RMS + 自适应阈值）：命令/确认 2s、口述 4s 尾静音自动结束；关键词只出现在确认回路（整句即答案，无歧义）与退出词（命令相整句本地匹配）。TTS = 浏览器 SpeechSynthesis 单槽队列，TTS 播完才开麦。命令/确认录音跳过 LLM refine（更快、保关键词），口述沿用用户 refine 设置。

### 8.12 Metrics 双账本（v1.44）

- **Agent 真实消耗**：Agent 驱动在事件帧的可选 `usage` 中上报单次真实模型响应；Codex 只取 `tokenUsage.last`，Pi 只取 `message_end`，ACP `usage_update.used/size` 仅保留上下文占用含义。Chat 将 usage 以 `turn_events.id` 去重写入 `chat.sqlite3.agent_token_usages`，并在启动时一次性回填历史 Codex `last`。
- **Hermes usage**：ACP 客户端保留 `session/prompt` 响应中的 usage（含 `cachedReadTokens/cachedWriteTokens/thoughtTokens`）；Hermes 将同一 Agent 进程累计值减去上一轮累计值，按 Turn 发布 `prompt_usage`，真实 notification usage 已上报时不重复计数。基线绑定会话进程，切换 Role/provider 创建的新进程独立计数。旧轮次未保存 prompt 响应，缺失数据不估算、不按会话总量摊派。
- **Viewer 自身调用**：`llm:_:complete` 和 HTTP facade 写入独立 `llm.sqlite3` 的 `llm_calls`/`llm_call_attempts`，RPC `tracking` 仅携带 purpose 与 Chat/Task/Turn/Dispatch 关联，不转发上游。缓存输入、cache-write 和 reasoning output 是子集，不重复加入 total；缺失 usage 保持缺失并显示覆盖率，不做文本估算，两套账不相加。
- **聚合 RPC**：`chat:_:metrics:dashboard` 汇总 Task、Prompt、Turn、Decision、工具调用和 Agent Token；`llm:_:metrics:dashboard` 汇总 Viewer call/attempt、用途、模型与 Task。两者接受 `{from,to,timezone,chat_id?,task_id?}`，按毫秒半开区间和本地日分桶。
- **来源归属**：`chat:_:metrics:dashboard.sources` 按执行时 `{role_id,name,agent,provider,model}` 分组，返回 `turns/turns_with_usage/usage_events/total_tokens`；同名 Role 用 ID 区分。Token 按发生时间筛选，关联范围外开始的 Turn，保留排行归属；Turn 数与覆盖率分母只按范围内开始时间计算。
- **前端**：`plugins/metrics` 提供日期/Chat/Task 筛选、日/周/月趋势、活动热力图及 Task/Turn/Role/Tool Top 10；Agent 与 Viewer LLM 分 Tab，避免重复解释。来源明细可搜索；热力图按独立所选指标着色，悬浮/焦点显示精确数字，点击筛选当天；曲线支持图例开关与鼠标/键盘数值查看。支持 CSV 导出、Task 选项分页和 Turn 事件触发的防抖刷新；两套 RPC 错误独立展示。

## 9. 进程模型与监督

- **内核只剩 message system + 唯一 autostart**：WS 端点、broker（publish 路由 + mailbox retained）、连接注册表（`plugins:_:list` mailbox + lifecycle 事件，WS 端点的自然副产品）。内核唯一的进程职责：拉起 `viewer.supervisor` 进程并在其崩溃时重生——bootstrap 的最小代价；除此之外内核无任何监督职能。
- **Boot 序列**：内核起 WS → 拉起 `viewer.supervisor` → supervisor hello → 读插件注册表 → 拉起 C1-C4 与全部功能插件。
- **所有后端插件 = 独立进程**，由 core plugin `viewer.supervisor` 拉起并监督（`hello` 握手 + 消费 lifecycle 事件/本地 SIGCHLD + 指数退避重启 + crash-loop 熔断 + per-plugin 日志）。supervisor 管别的插件用的全是现成原语——它是"插件可 spawn 子进程"（下条）的第一个用户。插件管理 RPC（install/reload/enable）也归它（§16-12）。
- **框架不区分 instancing 模式**：进程↔instance 的映射（单进程托管多 instance / 每 instance 一进程 / 混合）是**插件内部实现**，manifest 不声明、supervisor 不感知。supervisor 插件对每个插件只拉起一个 `backend/run`，职责到此为止。
- **插件可自行 spawn 子进程**（插件侧模式，如 chat 每 chat 一进程）：子进程用继承的 `--kernel-ws` 地址各自连内核、各自 hello（可带可选 `instance_id` 信息字段，用于 `plugins:_:list` 展示与 channel 归属）；内核眼里它们只是更多连接。子进程的生命周期（何时拉起、闲置回收、崩溃重启）由父插件用本地 PID 管理，框架零介入。
- **instance 唯一性/选举是插件侧模式**：本地 PID/线程管理，或经总线发 command 消息探测（无回应即无同 instance 在跑）——用开放订阅与 RPC 现成原语拼（§5.3）。
- **worker 概念删除**：chat 插件的 per-chat 子进程即 worker（插件侧实现）——Viewer/浏览器关闭不影响；旧 worker 的 DB 任务队列 + lease + pid handover 整套废弃。
- **DB 并发**：插件按数据归属自行保证（如每 chat 的行只由对应子进程写，原子 insert 即可）；插件级 DB 用 WAL 支持并发读。
- **core plugins** 是必启插件（内核启动序列的一部分），协议上与普通插件无异。
- 跨进程通信**只有一种协议**：内核总线的 WS 帧。既有模式的归宿：

| 旧模式 | 归宿 |
|---|---|
| DB 任务队列 + lease | **删除**（per-instance 进程取代 worker，见上） |
| pid + leadership handover | 沉淀为 supervisor 插件统一策略 |
| stdio JSON-RPC | 仅用于插件内部对接外部 agent（hermes/codex ACP） |
| HTTP + SSE | 合并进 http-gateway 插件 + 单条 WS |

- **内核重启：插件进程存活重连**（已定）：内核重启不杀插件进程（尤其不杀跑了一半 turn 的 instance 进程）；插件检测断连后自动重连重 hello。崩溃/关闭语义不变。
- 外部项目（infod/badminton）= 外部服务，由薄 adapter 插件桥接进总线。

## 10. Services 清单

### 10.1 内核（仅一个 + autostart）

| # | Service |
|---|---|
| K1 | Message Bus（§5：publish 路由 + mailbox + 护栏 + 连接注册表）+ 唯一 autostart（拉起 viewer.supervisor，§9） |

### 10.2 Core plugins（必启，经总线 RPC 消费）

| # | Plugin | 职责 |
|---|---|---|
| C0 | viewer.supervisor | 拉起/心跳/重启/熔断/日志全部插件进程；插件管理 RPC（install/reload/enable）归属（§9） |
| C1 | config-store | `config:_:get/set` 等 RPC channel；`plugins.<id>.*` namespace |
| C2 | instance-store | instance state CRUD（§7.2 数据落点）；自由 JSON，schema 归插件；每实例变更发 `instance-store:<plugin>:<instance>` mailbox（v0.72 起前端 files 实例注册表接入） |
| C3 | file-service | resolve/read/hash/raw/list：引用签发 + 目录列表（v0.21，收紧程度待决议 §16-5）+ pdfpage：PDF 逐页 WebP 栅格化 + 白边裁切（v0.71；v0.83 起横/纵百分比 `trim_x`/`trim_y`）+ 磁盘 LRU 缓存（v0.70）+ watch/unwatch：打开文件变更监听（TTL 续约、目录级 fsnotify + 巡检、digest 变更才广播 `file:_:changed`，v0.74）+ dirs_only 目录树列表、串行分片 du/progress/cancel、mkdir/delete（v1.07） |
| C4 | http-gateway | 单 WS 翻译器 + by-reference 数据面 + serve 前端静态资源 + `POST /api/admin/restart`（优雅自重启，v0.34）+ `POST /api/admin/build-restart`（后台 build 成功后自重启，v0.37）+ `POST /api/admin/schedule-restart`（武装并等空闲，空闲后后台 build 成功再自重启，v1.37）+ `GET /api/admin/schedule-restart`（状态 none/building/armed/failed，v0.43）+ `DELETE /api/admin/schedule-restart`（取消/复位，v0.44） |
| C6 | llm | 全局 LLM 转发层：`llm:_:complete` 纯转发 OpenAI 兼容端点；配置 `plugins.llm`（v0.48，§8.11）；独立 call/attempt Token 账本与 `llm:_:metrics:dashboard`（v1.43，§8.12） |
| C7 | voice-control | 全局语音控制：`voice-catalog:_:*` 目录合并 + 连续语音对话（LLM 直答或派发条目）+ 会话上下文压缩 + `chat:_:turn` 主动播报（v0.49，§8.11）+ 交互日志/可配置 prompt 模板/prompt 预览（v0.50，§8.11） |
| C5 | automation-engine | 后期（§7.5） |

### 10.3 前端 display 层（插件前端模块 `activate(ctx)`）

| # | Service |
|---|---|
| F0 | Bus client（单 WS 上的 subscribe/request/set） |
| F1 | Registry: 组件（instance.type → component） |
| F2 | Registry: 插件目录 / Dock providers/actions / 插件自有 `settings` 组件（统一由插件管理挂载） |
| F3 | Layout 插件 API（openPane/split/close；layout 自身可替换） |
| F4 | Input service（VoiceTextarea + voice 封装） |
| F5 | Render service（markdown/highlight/KaTeX/Mermaid） |
| F6 | Storage（namespaced localStorage） |

### 10.4 跨插件调用（三种，按耦合度）

1. **Bus pub/sub + slot binding**（最松）；2. **RPC**（中，只认 channel 名）；3. **Plugin API export**（最紧，manifest 声明依赖，经 RPC 调对方服务方法）。

## 11. 插件契约（manifest）

```json
{
  "id": "viewer.files",
  "version": "0.1.0",
  "process":  { "restart": "on-failure" },
  "frontend": { "entry": "plugins/files/index.ts" },
  "io": {
    "slots": [{ "name": "cwd", "type": "string", "description": "设置当前工作目录" }],
    "emits": [{ "channel": "files:cwd-changed", "type": "string" }]
  },
  "contributes": {
    "components":   [{ "type": "file-tree", "component": "FilesPanel" }],
    "sidebarTools": [{ "id": "files", "icon": "bi-folder", "title": "Files" }],
    "commands":     [{ "id": "files.refresh", "title": "Files: Refresh" }],
    "fileTypes":    [{ "extensions": [".md"], "preview": "markdown" }]
  },
  "dependencies": []
}
```

`hello` 握手时内核校验 channel 前缀归属（插件只能 publish/subscribe 合法前缀）。

## 12. 既有代码迁移映射

| 现状 | 归宿 |
|---|---|
| `main.py` 53 路由 | 大部分进 http-gateway 插件（代理总线）；file/config 进对应 core plugin |
| `events.py` SSE hub | 内核 broker + gateway 单 WS |
| `files.py read_config/write_config` | config-store core plugin |
| `terminals.py` | terminal 插件进程 |
| `super_workspace_*.py` runtime/worker | chat runtime 插件进程；handover 经验沉淀为 supervisor 策略 |
| `turn_summary.py` / `llm_client.py` | chat runtime 插件内部，或抽 agent service（§16-6） |
| `viewers/*.vue`、`stores/*`、`VoiceTextarea` | 前端 display 层插件模块与服务 |
| `paneToolbar.ts` | F 层 registry 模式原型，推广 |

## 13. 分期路线

| Phase | 内容 | 风险 |
|---|---|---|
| **0** | **协议规范冻结**：envelope/帧/RPC 错误分类/slots-emits 契约写成独立规范 + 类型定义 | 低，最关键 |
| **1** | 内核 broker + viewer.supervisor；config-store / instance-store / file-service core plugins；http-gateway + 单 WS；前端 bus client | 中 |
| **2** | **terminal 端到端**：第一个功能进程插件，PTY delta 过总线、slot binding 联通、前端组件渲染 | 中高（链路首验） |
| **3** | file viewers 前端模块 + fileTypes 聚合；by-reference 数据面 | 中 |
| **4** | chat runtime 插件（DB 迁移、turn summary、Hindsight）；chat pane 前端模块 | 高 |
| **5** | layout 插件化；automation-engine（常驻 binding 物化） | 中 |
| **6** | 外部项目 adapter；JSON 声明式 view（可选）；多机/NATS 平移（可选） | 按需 |

## 14. 插件包格式与开发流程

### 14.1 插件包 = 一个目录（通常就是一个 git repo）

```
my-plugin/
├── plugin.json          # manifest（§11）
├── backend/             # 后端进程代码，语言不限；入口 = 可执行 backend/run
├── requirements.txt     # Python 插件用（自带 uv venv）；其他语言换各自的依赖声明
├── frontend/            # Vue SFC + TS 源码
└── dist/                # 构建产物 frontend.js + sourcemap，经 WS push 给 gateway（§14.3）
```

### 14.2 SDK 两个半边

- **后端 `viewer-plugin-sdk`（Python）**：`Plugin` 基类 + `@slot` 装饰器 + `emit/request/set` 助手；`plugin.run()` 解析固定 cmdline 参数（§14.3 启动 ABI）连内核、完成 `hello`、分发帧到 slot handler。**SDK 是便利不是必需**——任何语言只要能连 WS、实现 §5 协议即可（§14.3）。
- **前端 `@viewer/plugin-sdk`（TS）**：`definePlugin({ components, activate, deactivate })` + ctx 类型；Vite library mode 构建，`vue`/`pinia`/SDK externalize。
- `viewer-plugin-template` 模板 repo 作为起点，含构建脚本与示例 slot/emit。

### 14.3 加载与安装（external plugin）

- 内核 config 维护插件注册表：条目指向 `~/.view/plugins/<id>/`（安装态）或**任意外部路径**（开发态，直接指向工作目录）。
- **启动 ABI（固定 cmdline 契约，语言无关）**：插件后端入口 = 可执行文件 `backend/run`（Python entry / shell 脚本 / 编译二进制皆可）；supervisor 插件用固定参数拉起：`backend/run --kernel-ws ws://127.0.0.1:<port>`，参数集仅此一项、全框架统一，后续按需追加遇到再加。插件 spawn 自己子进程时传什么参数（如 chat 插件给 per-chat 子进程传 `--instance-id`）是**插件内部 ABI**，框架不约定（§9）。supervisor 插件与被拉起的插件进程之间只约定这一组参数 + §5 协议。
- **前端资产管道（WS push + 内容寻址）**：所有插件（本地 supervised / standalone attach / 远程）hello 后经总线 RPC `gateway:_:assets:push` 主动 push 自己的 bundle 字节（§6.2 例外）；**gateway 不读任何插件目录**。gateway 存进内容寻址资产库 `~/.view/plugin-assets/<id>/<content-hash>/`，并维护 **`plugins:_:assets` mailbox**（id → url/hash）；shell 拿到的 URL 是 `/plugins/<id>/assets/<hash>/frontend.js`（与内核的 `plugins:_:list` 求交集后才成为入口，§8.6 规则 3b）。URL hash = 内容 hash，热更新 cache-bust 自动成立。SDK 在 hello 后自动 push，dev watch 模式下 dist 变化自动重推。资产相对路径允许 Vite 共享 chunk 使用的首字符 `_`；首字符不得为 `.` 或 `-`，仍拒绝绝对路径、`..` 和隐藏文件。
- 安装/卸载/启用/禁用/重载：经总线 RPC（如 `plugins:_:install/reload`）。
- In-repo core plugins 走 §8.4 阶段 A，不经此机制。

### 14.4 开发流程

1. clone 模板；`uv venv && uv pip install -r requirements.txt`；`npm install`。
2. 后端两种模式随时切换：
   - **standalone attach（调试首选）**：`backend/run --kernel-ws ws://127.0.0.1:<port>`（参数与 supervisor 插件注入的完全相同，只是手动传）——插件是 IDE 里的普通进程，pdb/py-spy/日志随便用，改完重启即可。WS（而非 stdio）传输使此模式成立。
   - **supervised**：路径注册给 supervisor 插件，由它拉起，崩溃自动重启，stdout/stderr 落 per-plugin 日志。
3. 前端：`npm run dev`（`vite build --watch` + sourcemap）→ 浏览器刷新对应 pane；Vue devtools 正常可用。
4. 联调：浏览器开插件 pane，全链路（组件 → WS → kernel → 插件进程）实时可见；消息用 bus-inspector 插件（A.10）排查。
5. 测试：SDK 提供 mock kernel/bus 做单元测试；e2e 用隔离实例模式。

### 14.5 版本与依赖

- 插件自带 venv（uv 创建），依赖与主项目完全隔离。
- SDK 版本与内核协议版本在 `hello` 握手校验，不兼容拒绝并提示。
- **插件间依赖不由框架管理**：作者在插件文档中声明依赖（如"消费 X 插件的 Y channel"），用户自行安装启用；开放订阅（§5.3）下依赖缺失只是"没有消息进来"，不会报错。
- 插件更新 = git pull + 重建前端 + `plugins:reload`。

### 14.6 远程插件（预留，延后实现）

总线层与资产层均已天然支持（wss；资产 WS push 与本地同一机制，§14.3）。相对本地插件的全部增量只剩：

1. **认证**：wss 握手带 token；
2. **`managed: false`**：hello 标志；远程插件自行启动，内核不 spawn、不重启，只做心跳观察与断连注销。

复杂度评估：低，不动架构。内核间 federation（多机多内核）是更大的变体，见 §16-11。

## 15. 风险与对策

1. **一切异步化的调试成本**——trace_id 全链路 + bus-inspector 插件（A.10）。
2. **协议一次要设计对**——Phase 0 独立规范文档，先冻结再写码。
3. **分布式状态排错难**——mailbox "当前状态总览"调试视图（经 gateway 展示）。
4. **工程量大**——每 Phase 端到端可跑；旧系统并行存活直到对应 Phase 切换（strangler 模式）。
5. **自动化死循环/风暴**——§5.4 三护栏第一天内置。
6. **范围控制**——框架只长当前插件需要的能力。

## 16. 待决议问题

> 已敲定条目已全部移出本节（决议正文见对应章节，历史见 §18）。

5. file-service 收紧程度：插件经它读写文件（可控、可审计）vs 插件直接摸文件系统（现状、自由）。
6. Agent service：core plugin 还是 chat runtime 插件的内部能力。 → **已定（v0.23）**：皆非——agent 实现拆为独立 headless 功能插件族 `viewer.agent-*`（无 UI 单实例服务插件，统一总线契约，见 A.7）；chat 只经契约消费，不认识任何 provider 实现。
10. 插件前端 TS 类型与后端 envelope 类型的单一来源（schema 生成？）。
11. 多机场景的内互联结（**暂缓**，v0.18）：当前只考虑单机 localhost；多机 federation 暂不考虑，NATS 平移路径保留（§4），触发条件以后再说。
12. 总线二进制编码升级（**暂缓**，v0.70）：MessagePack over WS binary frame（协议语义不变，§6 预留路径），收益 = 去 base64 33% 膨胀 + 编解码开销。触发条件 = 出现第二个以上大二进制负载场景（pdfpage 之后），或实测 JSON/base64 开销占总线流量 >30%；升级时 kernel + go/python/ts 三 SDK 一起换，`protocol_version` flag-day 切换不做双栈。不选 protobuf：bus payload 由插件自由定义，schema-first 与开放 RPC 语义冲突。

## 17. 分发形态与 Go 主线

- **核心集 = 单一静态二进制**：内核 + 全部 core plugins（supervisor / config-store / instance-store / file-service / http-gateway / bus-inspector / terminal）+ 前端（`go:embed` 内嵌 dist）用 **Go** 实现为单个二进制，交叉编译分发（无运行时依赖、无 venv、RSS 一个数量级下降）。
- **进程模型**：核心集从「每插件一进程」收进**单进程 goroutine 插件**（编译期 registry 注册，panic 隔离到插件粒度）；每个 in-process core plugin 仍通过 loopback WebSocket 与 kernel 通信，复用同一线路协议，不存在第二套进程内 transport。外挂/第三方插件**维持独立进程**连总线，语言无关（v0.13 启动 ABI + wire protocol 保证），不打包进二进制。
- **数据库访问一律 ORM**，禁止裸 SQL：Go 侧定 **GORM**（AutoMigrate 管 schema 演进）；SQLite 驱动用 **modernc.org/sqlite**（纯 Go，CGO 关闭，交叉编译不受损）。
- **仓库结构定稿（v0.33）**：Python 参考实现（`next/`）与 `next-go/` 目录已删除；Go 主线（`cmd/`、`internal/`、`web/`、`scripts/`）上移至仓库根，单一 Go module（`viewer`）自根构建；SDK 按语言归入 `sdk/{go,python,ts}`；前端在 `frontend/`。测试即规格：`scripts/smoke_*.py`（Python SDK 黑盒）+ `sdk/ts` vitest 直接验证 Go 内核（`VIEWER_KERNEL_BIN` 可覆盖）。

## 18. 修订记录

- **v1.49**（2026-12-07）：**文件管理器每次打开独立预览**——文件选择不再更新或聚焦管理器配对的 `viewerId`，而是始终创建独立 `file-viewer` 实例并在新 Pane 打开；管理器只持久化 `{dir,showHidden}`。每个预览可独立 pin，多个固定文件同时显示在 Sidebar。

- **v1.48**（2026-12-07）：**Chat 消息正文直接使用内容字号**——移除共享 TurnContent 的 ×4/5 正文缩放，聊天消息和 Decision 来源消息的正文与 Settings 内容字号一致；UI 字号不再与默认聊天正文形成误导性的同值，既有标题、代码和细节钉值优先级不变。
- **v1.47**（2026-12-06）：**排队普通消息在出队时补齐 Decision 关联**——普通消息除入队接单时关联唯一 pending Decision 外，实际出队执行前再检查一次；因此上一轮在消息等待期间生成的 Decision 由该 queued reply resolved，记录回复文本与 `resolved_dispatch_id`，不再残留可操作 pending。既有接单关联不重复执行，其他 Task 与队列顺序不受影响。
- **v1.46**（2026-12-04）：**Agent 本地文件链接**——统一 Viewer post-prompt 在非 Raw Turn 中注入 `viewer-file:///绝对路径` Markdown 链接规则；共享 TurnContent 解析并拦截该 scheme，经 Shell instance adapter 打开 file-viewer，不引入新的 Chat 文件数据面。
- **v1.45**（2026-11-24）：**Task 普通打开直接定位最新消息**——打开或切换 Task 时立即清除上一 Task 时间线，请求最新历史页并置底；普通滚动位置不再持久化或恢复，只有 Decision 来源跳转使用一次性锚点。
- **v1.44**（2026-11-20）：**Metrics 来源归属与 Hermes 采集**——ACP 保留 prompt 响应 usage；Hermes 以进程内累计差值上报且避免与通知重复。聚合新增执行时来源与覆盖率、跨日期 Turn 归属、按 Role ID 区分同名角色；前端加入热力图指标/详情/日期筛选、交互曲线、来源搜索、Task 分页和 CSV 导出。
- **v1.43**（2026-11-18）：**Metrics 双账本与真实 Token 采集**——统一 Agent usage 模型，Codex 只取 `last`、Pi 只取 `message_end`、ACP 上下文占用不计消耗；Chat 新增 `agent_token_usages`、历史 Codex 回填和 `chat:_:metrics:dashboard`。LLM 新增独立 `llm.sqlite3` call/attempt 账本、RPC/HTTP 真实 usage 与 `llm:_:metrics:dashboard`。前端新增 Metrics 插件，提供筛选、趋势、热力图和 Task/Turn/Role/Tool Top 10；缓存/reasoning 不重复加总，两套账不相加。

- **v1.42**（2026-11-18）：**来源 Turn 的后台进程计数与详情**——Chat 在 background block 和实时 active/inactive 帧中保存并发布来源 `turn_id`，Task history 新增 `background_turns` 快照；进程列表变化但仍有存活项时也发布增量。`TaskPane.vue` 在来源 Agent 名称旁显示后台数量，浮层列出命令、PID 和进程会话 ID，重载后可恢复，结束事件只清除对应 Turn。当前只有 Hermes 实现 provider 后台进程 RPC，其他 Agent 不显示该入口。

- **v1.41**（2026-11-18）：**Browser Page 关闭 pane 后保留 Dock 恢复入口**——Browser Dock 直接映射后端状态中的所有已打开 Page，不再过滤 `watchers=0` 的条目。关闭 pane 仍只 unwatch 并停止无人观看的视频流，不关闭 Chrome Page；点击保留的 Dock 条目通过统一 instance adapter 重新打开同一 `page_id`，显式 close Page 后才从状态与 Dock 移除。

- **v1.40**（2026-11-18）：**新 pending Decision 取代同 Task 旧 pending**——Turn 结束持久化新的 pending Decision 时，同事务取消同 Task 全部其他 pending Decision 并逐条发布状态更新；`dispatching`、resolved/cancelled/invalid 历史和其他 Task 不变。重复 Turn 检测仍由 `source_turn_id` 唯一约束幂等，后台完成唤醒不再累积 pending，旧项保留为 cancelled 历史。

- **v1.39**（2026-11-17）：**Browser 前端资产与 plain HTTP 初始化修复**——资产路径校验接受首字符为 `_` 的 Vite 共享 chunk，上传与同源 serving 使用同一规则。`@viewer/bus-sdk` 公开 `uuidv4()`，Browser pane 不再直接调用仅安全上下文可用的 `crypto.randomUUID()`。

- **v1.38**（2026-11-16）：**Dock 额度节奏与供应商配额 RPC**——新增 `llm:_:usage` 和 `viewer.agent-codex:_:usage`，分别归一化 Kimi Coding Plan `/usages` 与 Codex App Server `account/rateLimits/read` 的 5 小时/周窗口，凭据留在各后端插件。`UsageDock.vue` 只在 Dock 展开时显示底部额度区，以同一轨道对照已用额度和周期时间，优先提示短窗口用尽；详情支持刷新、准确重置时间及 Kimi 跟随 active/固定 profile，无法确认固定周期时只显示余量。

- **v1.37**（2026-11-15）：**计划重启改为空闲后构建**——`POST /api/admin/schedule-restart` 只武装等待；watchdog 检测系统空闲后运行 release build，成功直接优雅重启，确保二进制包含等待期间 Agent 对 Viewer 自身完成的修改。共享构建守卫被占用时保持 `armed` 稍后重试；构建失败落 `failed`，等待及构建中均可取消。

- **v1.36**（2026-11-15）：**Decision Center 来源与摘要阅读顺序**——待处理条目按 Chat/Task 来源行 → 普通字重摘要 → 可折叠来源消息 → 回复选项排列；摘要不再作为加粗标题，来源消息与回复控件纳入同一左侧竖线，历史摘要同步取消加粗。

- **v1.35**（2026-11-15）：**每轮 Decision 兜底与任务化标题**——非取消 Turn 未输出 marker 时，Chat 自动持久化以 Task 精炼标题为摘要、仅含内置结束动作的 pending Decision；没有 assistant 消息时以来源 dispatch 的用户消息定位。post-prompt 将 `question` 定义为任务特定的本轮内容摘要，禁止通用问句，空标题在前端回退为 Task 标题。非法 marker 仍保留 invalid 诊断，取消 Turn 不生成 Decision。

- **v1.34**（2026-11-13）：**紧凑 Task 摘要与最近任务上下文收口**——Turn、rolling Task 和 final Task Summary 只描述已完成工作及结果状态，prompt 要求 400 字符内、一个短段落或最多三条 bullet，不再生成未决问题、建议下一步、验证命令或结果、提交/重启状态或建议等交接信息。fresh Context 的跨 Task 层只从同 Chat 最近 5 个 ended Tasks 的 completed final summaries 中选取，默认总正文预算降为 3000 字符，短摘要不会导致更多旧任务回填。

- **v1.33**（2026-11-13）：**Decision 阅读顺序与内置结束选项**——pending 条目先展示来源 Turn 消息，再展示 Decision 控件；正文完整展开，由 Center 列表统一滚动，不再使用内部 max-height。有效 Decision 缺少 `end_current_task` 时，Chat 自动追加固定 `option_id=viewer-end-current-task` 的「结束当前 Task」受控选项，Agent 已提供时不重复；升级前的 pending Decision 在读取与回复路径也补齐同一内置动作。

- **v1.32**（2026-11-13）：**Chat 分组计数改为紧凑彩色数字**——`DockInstanceGroup.meta` 改为带语义色调和可选 tooltip 的摘要分段，shell 统一渲染。Chat 分组只显示 running/idle 数字，running 为绿色、idle 为普通文字颜色，不再显示状态文字和分隔符；空 pinned 分组仍显示两个零计数。

- **v1.31**（2026-11-13）：**Decision 回复统一走 Auto Route dispatch**——Decision 不再继承来源 Turn 的 Role、Provider session 或 `continue_turn_id`；专用回复与自动关联的普通回复都只保留 Decision 生命周期关联，并与普通发送一样异步调用 LLM 重新选择 Role。选中同一 Role 时仍按其 Task/RoleSession 正常复用会话，选中其他 Role 时通过 Task 上下文接续。`end_current_task` 内置控制动作仍不新增 dispatch/Turn。

- **v1.30**（2026-11-13）：**Decision Center 紧凑历史、Turn 正文合并与分页查询优化**——resolved/cancelled/invalid 历史默认收成单行 disclosure，展开时懒加载来源 Turn；连续 assistant 消息逐条隐藏有效 marker 后合并为一个 Agent 正文，invalid 保留原文。pending/history 使用每页 50 条的上一页/下一页游标导航，不再持续追加 DOM。列表直接查询带 `(status,created_at,id)` 复合索引的独立 `decisions` 表，当前页 Task 标题改为一次批量查询；来源消息仍只在展开时按 Turn 读取，不做全历史 parse。

- **v1.29**（2026-11-12）：**Chat 发送接单与 Auto Route 解耦**——发送在消息和初始 routing 回执持久化后立即返回；按 Task 串行的后台 worker 保持发送顺序并更新最终回执，失败写入可见 error block，启动时恢复中断的 routing 状态。Auto Route 独立使用 `dispatch_router` 配置，默认 `k2.8`、15 秒、`reasoning_effort=none` 与 `temperature=0.6`。
- **v1.28**（2026-11-12）：**Chat 分组运行计数与 Dock 行样式统一**——`DockInstanceGroup.meta` 提供插件声明的响应式分组摘要，缺省仍为实例总数。Chat 分组按 Task 自身运行标志显示 `N running · M idle`，空 pinned 分组显示两个零计数；分组行与普通 Dock 实例行统一图标尺寸、字体、行高和间距。
- **v1.27**（2026-11-11）：**Pi 原生 RPC Agent 接入**——新增 `internal/pirpc` 与 `viewer.agent-pi`，复用统一 Agent start/prompt/cancel/catalog 和 raw-plus-block 事件契约，不增加 ACP 桥接。持久化 `sessionFile`，等待 `agent_settled` 后获取 `get_session_stats` 并结束 Turn；扩展 UI 请求自动取消，写/编辑保持普通工具语义，无法归一化的事件保留 `other` 与原文。
- **v1.26**（2026-11-11）：**浏览器本地恢复 Sidebar 与 Pane 工作区**——完整 split tree、Pane 实例身份、active pane 和浮动几何保存到 `viewer.layout.workspace.v1`，在插件激活前恢复，防抖保存并在 `pagehide` 补写；损坏快照回退为空工作区。Chat 分组展开集合持久化到 `viewer.dock.expandedGroups.v1`，固定展开/宽度沿用现有本地设置；hover/menu 不保存，工作区与 Dock UI 状态不跨浏览器同步。
- **v1.25**（2026-11-11）：**清理退役 Chat 路径并同步现行契约**——移除 `parallel_dispatch`、匿名/lane runtime、失效 Context recycle 配置与一次性 coalesce 工具；ACP/Codex 共用 payload helper。修正 `new_each_run` fresh 语义、Turn started/running 顺序和 Tasks 页过期刷新；同步 ended Task 续聊、loopback transport、`no_route` 与 asset 上限文档。
- **v1.24**（2026-11-11）：**移除一次性迁移与修复工具**——删除 Chat-level 离线迁移命令、实现、测试及历史 Python 迁移脚本；Task-first 只维护当前 GORM schema，正常运行时不读取旧 Branch/DAG 数据库。
- **v1.23**（2026-11-10）：**Chat 手动持久化排序**——Chat 设置列表提供上下移动，`chats:reorder` 事务性保存完整 `position` 顺序，Sidebar 可见 Chat 分组严格跟随；pin/updated_at 不再改变位置，新建 Chat 追加末尾。
- **v1.22**（2026-11-10）：**Pinned Chat 空分组常驻 Dock**——复用 Chat 管理中的 pin：pinned Chat 即使没有 open Task 也保留计数为 `0` 的 Chat 分组和「＋」新建入口；unpinned Chat 在最后一个 open Task 结束后移除。`DockProvider.groups` 支持声明无实例弱分组，Task 实例仍只包含 open Task。
- **v1.21**（2026-11-10）：**Dock 实例表现与行为归插件**——`DockInstance.open/meta/actions` 分别定义点击行为、右侧动态文字与按钮；shell 统一渲染 icon → label → trailing 内容。显式 singleton instance 可固定驻留，Decision Center 使用普通 `main` item，不再占用 Dock-foot。`provider.remove` 删除，文件入口的 unpin 由插件 action 提供；Chat/group 使用对话图标。
- **v1.20**（2026-11-09）：**独立 Decision Center 与来源 Turn 上下文**——全局 Center 拆为独立前端插件，Chat 仍唯一拥有领域数据与事务；插件采用 event-trigger + RPC reconciliation，不直接读 SQLite。单列表 pending 优先、历史置后并按状态着色，不显示 Turn 完成。`decisions:context` 返回来源 Turn 的 user/assistant 可见消息，展开区复用 `TurnContent` 且关闭 activities。
- **v1.19**（2026-11-09）：**Decision 排除行内代码标签**——candidate 检测与 parser 均忽略 Markdown inline code span 中的开闭标签，协议说明不再产生伪 invalid Decision；非代码标签与核心语法校验不变。
- **v1.18**（2026-11-09）：**Decision 每轮提示、受控结束动作与 Role 活动高水位**——Decision post-prompt 独立于 Role prompt，fresh/resumed/bridge 均在完整用户 prompt 末尾追加一次，raw 不注入。`option_action: end_current_task` 只由持久化 option 的 `option_id` 触发，直接 resolve Decision 并结束原 Task，不创建 Agent Turn。已结束 Turn 以 `ended_at` 推进 bridge 高水位。
- **v1.17**（2026-11-09）：**主题配色收敛与 Task 运行状态归属**——外观仅保留 4 基色 + 代码颜色，语法 token 统一派生并移除高级颜色定制 UI；Dock running 只读 Task 自身标志。Task 级 stop 注册到 pane chrome，移除导出按钮与正文 max-width。
- **v1.16**（2026-11-08）：**Plain HTTP UUID 兼容**——统一安全/非安全上下文均可用的 UUID 生成，修复局域网访问时 Composer 等子组件初始化空白。
- **v1.15**（2026-11-08）：**预览构建/重启与 Composer 根布局**——支持任意预览二进制路径、按进程代际刷新重启页面，并将 composer 移出消息 overflow 容器。
- **v1.14**（2026-11-08）：**Chat 分组默认折叠**——移除 chevron，点击 Chat 名称切换展开/折叠；刷新后全部恢复折叠。
- **v1.13**（2026-11-08）：**紧凑 Dock 与 ended Task 显式续聊**——压缩分组/Task 行高并取消条目 gap；ended Task 始终显示 composer，人工发送以 `reopen_ended=true` 恢复 open 后继续 dispatch，旧 summary 取消 final 标记但保留文本。其他 ended 写边界不变。
- **v1.12**（2026-11-08）：**Task-first Dock 分组导航与快捷创建**——全部 open Tasks 按 Chat 弱分组显示，running 优先，组内直接新建并打开 Task；导航只读取元数据。open Task composer 固定为独立底部 footer，ended Task 保持只读。
- **v1.11**（2026-11-07）：**Chat Task-first、Decision Center 与 Programmatic Shell**——以 Task/Turn/RoleSession 取代 Branch/DAG/lane，补充分层 Context、精确滚动摘要、幂等 dispatch 与平铺 Decision 协议。前端增加跨 Chat Task 管理、全局 Pending/History Decision Center、有限历史窗口，以及按浏览器 conn 隔离的 Shell open/panes RPC。旧数据仅可通过显式离线命令迁移 Chat/Role/routing 设置。
- **v1.10**（2026-11-05）：**大目录分页、可调目录树与大小订阅修复**——目录列表默认/上限分页为 100/200，流式读取并只 stat 当前页，响应携带 next offset 和 has-more；文件列表滚动增量加载、树节点按需加载更多，树宽可拖。跨实例目录大小订阅改用可等待的全局 bus，消除订阅建立前完成事件丢失及 pane 关闭退订导致的永久 pending。
- **v1.09**（2026-11-05）：**跨实例上传队列与进度面板**——上传任务、扫描与 worker 提升为浏览器 Tab 内模块单例，所有 File Manager 实例共享；pane 关闭/重开不丢状态。标题栏动作切换浮动面板，XHR 真实字节进度驱动总体/逐文件百分比、平均速度与 ETA；隐藏面板不中断任务，完成事件刷新所有正在查看受影响目录的实例。
- **v1.08**（2026-11-05）：**文件夹拖放上传**——同步捕获拖放 entry，递归分批扫描并按相对路径生成目录/文件任务；目录先于子项上传，支持空目录、已存在目录合并和混合多选，目标根目录在 drop 时固定。浏览器不提供软链接元数据，因此不保留软链接。
- **v1.07**（2026-11-05）：**文件管理器目录树、动态大小、管理操作与拖放上传**——目录列表支持 `dirs_only`；目录统计改为串行分片队列与 `file:_:du:progress` 动态结果，支持取消、部分结果和同路径去重；新增目录创建/递归删除与懒加载目录树。文件选择和多文件拖放共用顺序上传队列，入队固定目标目录，保留覆盖确认。
- **v1.06**（2026-11-04）：**文件管理/预览拆分、目录统计与流式上传**——独立 `file-manager` / `file-viewer` 实例和配对打开语义；`file:_:du` 按需可取消统计且不跟随 directory symlink；独立 upload ticket + `/api/files/upload` 原始字节数据面，同目录临时文件原子发布，无覆盖 `RENAME_NOREPLACE` 防竞态，确认覆盖前不签 overwrite ticket。
- **v1.05**（2026-11-03）：**进一步收敛标题字号**——H1/H2 默认派生系数改为 ×11/10、21/20（1.1×、1.05×），默认内容字号 15px 时为 16.5/15.75px；H3/H4、粗体与细节定制钉值优先级不变。
- **v1.03**（2026-11-02）：**分支后台运行指示补齐**——`chats:list` 新增 `background_branch_ids`，background feed 的结束帧也携带 `branch_id`；分支 spinner 与 merge/archive guard 同时覆盖 running turn 和 background hold，并支持重载快照恢复。
- **v1.02**（2026-11-02）：**弱化标题字号层级**——H1–H4 默认派生系数改为 ×6/5、11/10、1、14/15（默认 18/16.5/15/14px），保留粗体；聊天标题直接使用同一组主题字号变量，取消旧的二次缩放系数。
- **v1.01**（2026-11-02）：**Dock 去常驻工具入口 + 聊天管理并入聊天设置**——singleton 只保留「＋」入口，创建返回 id 可直接开 pane；Dock 仅显示置顶聊天/文件与有 watcher 的 Browser Page，终端不占位。聊天管理独立插件删除，聊天/Roles/路由成为聊天插件设置，MasterDetail 归 shell。
- **v1.00**（2026-11-02）：**统一插件目录与插件自有设置**——`definePlugin` 增加 `name/settings`，loader 统一注册并在热卸载时清理；插件管理合并内置（默认启用）与外部插件，以独立 settings ctx 挂载插件组件。语言模型、语音控制迁入，独立 Dock 面板移除；Browser MCP 支持持久化启停与 loopback 端口热切换。
- **v0.99**（2026-11-02）：**chat 实时帧 branch 归属与消息时间**——筛选视图对未知归属实时帧先 deferred，归属补齐后仅接纳当前线并清理其他线误入项；无 `branch_id` 的 phase 不擦除映射。消息时间按本地自然日显示时分或日期+时分。
- **v0.98**（2026-10-25）：**InputSession 发送意图与 queue/draft 生命周期**——输入会话绑定 branch、queued-update 模式和本地 revision，语音/面板关闭/发送完成均使用冻结快照，不清除后续输入；queued-edit 与普通草稿分离并可跨面板关闭保留语义。Draft 校验活跃线并在删除时级联清理，源线有草稿禁止 merge/archive；queue 拒绝路径不再污染 raw 状态。
- **v0.97**（2026-10-25）：**chat branch 数据归属与视图瞬态隔离**——续接继承源 turn 的存活工作线，merged 线沿合并链解析；router history 使用目标线 DAG 成员，summary query 按 dispatch id 关联。前端切线清理旧流式缓冲并退出 queued-edit；optimistic send/turn 分别绑定 branch 与 dispatch×role，按归属显示和对账。
- **v0.96**（2026-10-24）：**异步生命周期与可靠性收口**——supervisor 保留 disabled registry 行、管理写事务串行化/失败回滚、per-plugin 操作排序且删除后禁止排队 start 复活；崩溃计数仅稳定窗口或手动启动清零。外部 loader 失败 hash 定时重试，`activate()` 异步失败完整回滚；资产按累计文件/总字节实施上限。chat 分页与 delta 统一 generation 防旧回写，增量三页未闭合即最新页重载，detached 缓存不冒充 live edge；PDF/TeX/Notebook 补齐刷新、取消和 Blob/定时器清理，文件 RPC 归一到 `fileData.ts`。
- **v0.95**（2026-10-23）：**文件下载**——`/api/files/raw?download=1` 回 `Content-Disposition: attachment`（UTF-8 filename*，ServeContent 流式不变）；files 面板 chrome 新增下载按钮（ticket URL 拼参数 + `<a download>`）。
- **v0.94**（2026-10-23）：**ipynb ANSI 完整渲染**——notebook 文本输出经 `ansi.ts` 渲染为 span（SGR 16/256/真彩 + 样式，`\r` 行覆盖/`\b`/CSI K，其余丢弃），不再剥除；截断先于渲染；调色板 xterm 固定值。
- **v0.93**（2026-10-23）：**ipynb 预览（纯前端）**——files 插件新增 `.ipynb` kind：notebook JSON 走 ticket/raw 数据面（绕 1 MiB bus 上限）；markdown cell 共享 markdown 管线，code cell hljs+行号+执行计数 gutter；输出：stream/stderr、栅格图、SVG data-URL（禁脚本）、html 沙箱 iframe（无 JS）、JSON pretty、traceback 剥 ANSI；64K 输出截断；reload 保持挂载恢复滚动。
- **v0.92**（2026-10-23）：**Raw 发送模式**——composer 新增持久 per-line raw 开关（浏览器本地按 chat+branch 记忆）；raw 发送零注入（无公共/role prompt、无 line context、无桥），session 照常 resume，写侧（summary/retain）照常；排队消息与后台续跑继承 raw。
- **v0.91**（2026-10-14）：**LaTeX 预览滚动保持**——FilePreview 同路径重载保持旧渲染挂载（消除卸载导致的滚动丢失与 loading 闪烁，内容未变零重渲）；TexPreview 重渲锚点恢复（文本键优先、索引路径兜底、比例最后；图片/字体异步落地后重锚；用户滚动即锁定；切文件不锚定）。
- **v0.90**（2026-10-13）：**LaTeX 预览增强**——出版类前置元数据预处理（`\title[..]`/`\author[..]` 剥可选参数、`\affil`→`\thanks`、命令式 `\abstract`→环境式、解 `\fnm/\sur/\org*` 等，行数不变；真实 sn-jnl 论文 46 警告→0）；PDF 图经 `file:_:pdfpage` 栅格化内联（blob URL，随重渲回收），EPS 仍链接片；引用悬停显示文献条目全文 tooltip；titleblock/abstract DOM 重排修正。代价：作者↔单位上标编号丢失。
- **v0.89**（2026-10-13）：**LaTeX 文件预览**——files 插件新增 `.tex` kind（`TexPreview.vue`）：faster-latex WASM 引擎（`@arena.ai/faster-latex`，懒加载 chunk）浏览器端整文档渲染，公式为原生 MathML；`\input/\include/.bib` 经 `file:_:read` 组成虚拟文件映射，`\includegraphics` 改写为 ticket URL（不可显示格式→链接片）；引擎 article 样式表注入 `<head>` + `--fl-*`/字体/标题字号桥接主题与字号系统；防抖 250ms，无后端改动。
- **v0.88**（2026-10-07）：**字号系统（浏览器本地）**——UI 字号（`--font-size-ui`，默认 12）+ 内容字号（`--markdown-body-font-size`，默认 15）两个基础字号，存 localStorage（per-browser，不走服务端同步）；派生字号（ui-small/H1–H4/代码）改为 `.app-shell` 上的精确分数 `calc()` 系数，chat 紧凑渲染与终端字号挂内容基准；设置新增「字号」组（基础两项 + 细节钉值，同款自动/定制交互）；主题高级定制移除 bodyFontSize/codeFontSize（避免双系统抢同一变量）；默认值逐项等于旧固定字号，升级零视觉变化；约 50 处硬编码 px 清扫为 var/calc。纯前端，无后端改动。

- **v0.87**（2026-09-23）：**文件图片预览走 §6.2 by-reference 数据面**——`file:_:ticket`/`file:_:ticket:resolve`（HMAC 短效 ticket，每进程随机密钥）+ gateway `GET /api/files/raw`（ServeContent 流式，Range/条件请求内建，MIME 按扩展名显式映射）；files 图片预览从 bus base64 切到 ticket URL，删除 16 MB 内联上限；`file:_:read` 加帧上限硬守卫（超限回 `too_large`，修复大 PNG 回复帧被内核静默抽掉表现为前端 RPC 超时）。坑点：前缀订阅下 `file:_:ticket` 会收到 `ticket:resolve` 帧，handler 按精确 channel 分流。
- **v0.86**（2026-09-23）：**composer 草稿绑定发送目标线 + 分支 tab 选择按窗口隔离**——草稿服务端行从每 chat 改为每 (chat, branch)（新表 `chat_drafts`，RPC 带 `branch_id`，human send 只清目标线）；ComposerBox 绑定 sendBranch 口径的目标线，切线即换草稿，同线跨设备同步不变。分支 tab 的 localStorage key 加 sessionStorage windowId 前缀，多窗口不再互相覆盖选择（refresh 后 tab 跳变修复），旧 key 一次性迁移。
- **v0.85**（2026-09-22）：**PDF 主题映射**——files pane chrome 新增「跟随主题配色」开关（仅 PDF，缺省开，随实例持久化）：PdfPreview 以 SVG `feColorMatrix` 把页面亮度映射到主题 canvas/text 色（白→canvas、黑→text），纯前端表现层，栅格/两级缓存/服务端零改动、切换不重取；插图一并双色调化（栅格不可分），可逐 pane 关闭。
- **v0.84**（2026-09-21）：**chat 多视图入口修正**——「在新面板打开」action 强制 split 新 tile（`openInstance` 新增 `opts.newPane`），不再受 openMode=replace 影响原位顶替当前 pane。

- **v0.83**（2026-09-21）：**pdfpage 白边裁切百分比化**——RPC 新增可选 `trim_x`/`trim_y`（0–100，缺省 100 = 全切，0 = 不切，逐轴独立）；管线改 `%@` 探测内容包围盒后按百分比插值裁剪（不再实际 `-trim`），缓存 key 带 trim；前端 files pane chrome 加「页边距裁切」滑杆面板（横/纵两条，松手提交），设置随实例持久化。

- **v0.82**（2026-09-20）：**chat 多视图**——同一聊天可多 pane 并排（副本实例 id = `chatId#<后缀>`，pane chrome action 创建）；聊天身份/视图身份拆分，分支 tab/缓存/输入会话 per-view 独立，dock 打开判定前缀匹配；纯前端，后端按线键并行天然支持。详见头部 v0.82 变更条。
- **v0.81**（2026-09-20）：**主题定义迁服务端**——主题定义（内置编辑 + 自定义主题）存 instance-store（`shell`/`themes`），跨浏览器/机器保留，mailbox 实时同步 + 重连对账（server wins）；活跃主题 id 留浏览器本地（每设备可不同）；`viewer.themes.v2` 降为启动缓存 + 一次性种子。纯前端改动（复用 C2 机制）。详见头部 v0.81 变更条。
- **v0.80**（2026-09-20）：**主题系统 v2（基色派生模型）**——主题 = 4 基色（背景/面板/文字/主题色）+ 高级覆盖表，其余颜色默认值经 `styles.css` `.app-shell` 块的 `color-mix()` 派生；`data-theme` 由 canvas 亮度自动算出（scheme 不再是主题属性）；消息样式并入主题派生体系且按主题独立（修复 markdownStyle 覆盖明暗共用缺陷），`stores/markdownStyle.ts` 与两个旧 localStorage key 删除；设置 UI 收成单个「外观」组（主题下拉 + 4 基色 + 实时预览 + 高级定制折叠区）。详见头部 v0.80 变更条。
- **v0.79**（2026-09-17）：**chat 轮次完成系统通知**——chat 插件的全局 `chat:_:turn` 订阅（dock 状态点同一挂点，与 pane 是否打开无关）在 turn `completed` 时发浏览器系统通知：仅当 viewer 页面不可见（`document.hidden`；页内未读已由 dock 点覆盖）且开关开启且通知权限已授予。开关在 设置 → 聊天（`chatSettings.turnNotifications`，localStorage，默认关），开启动作即 `Notification.requestPermission()` 的用户手势，被拒/不支持在开关旁明示。通知 title = 聊天名、body = 角色名 + 完成/失败原因，per-chat `tag` 去重（多角色批次合并为一条），点击通知 `window.focus()` 并打开对应聊天 pane。纯前端，无后端改动；页面关闭即收不到（Web Push 为明确的非目标）。
- **v0.78**（2026-09-17）：**归档 = 合并进「归档」线 + 分支条计数徽章与「已归档」区移除**——①`branches:archive` 语义重定义为单步合并：源分支图 graft 到 chat 的终端归档线（确定性 id `archive:<chatID>`、名「归档」，首次归档时在合并事务内诞生，合并失败不留空线），被归档内容由此留在一条真实可查看、可派发、可再分叉的线上（从被归档 turn 分叉沿 `merged_into_branch_id` 链归属归档线）；归档线是终态汇点——拒绝作为 merge/archive 源、拒绝删除（mergeLines 源校验 + `branches:delete` 守卫）。②归档线自身是普通 open 分支（分支条正常 tab、可正常派发），「已归档」按钮与展开列表从分支条移除——查看归档内容 = 选中「归档」tab；v0.66 的 archive-only 搁置语义不再产生（旧数据行仍按只读处置）。③分支 tab 计数徽章移除：`chats:list` 的 `include_counts`/`line_message_counts`、批次落定后的 `chat:_:branch` phase `head` 帧与前端 `lineCounts` 一并删除（徽章是其唯一消费者）。
- **v0.77**（2026-09-17）：**引用按钮收进信息条 + 合并线 turn 可再分叉**——①chat 引用按钮从逐文本段 hover 浮钮收进消息盒顶信息条（与 fork 按钮并列，每盒一枚）：引用目标 = 盒内最后一条文本消息（user 盒即其唯一消息，role 盒为 turn 的最终文本），pending/发送中/发送失败盒无持久化消息、不显示；逐段 hover 机制与样式删除。②`branches:create` `from_turn_id` 放宽：fork turn 落在**已合并**线上时沿 `merged_into_branch_id` 链解析到存活线（16 跳上限防环；链终点为主线则 `parent_branch_id=""`）——其内容已并入合并目标历史，分叉 = 从目标线该点带出共享历史；**archive-only（搁置）线保持只读**，其 turn 不可分叉。前端 canFork 同口径：按 `merged_at` 区分合并线与搁置线。

- **v0.76**（2026-09-16）：**chat 分支可见性过滤下沉后端（view_filter）**——`chats:list`/`blocks:list` 新增 `branch_ids`：后端按选中线的 snapshot 闭包并集（含在飞 turn 与排队 dispatch）服务端过滤分页（500 行扫描块攒页），`has_more` 为视图级语义、传输只含可见消息；`chats:list` 新增 `include_counts` 返回 `line_message_counts`（每线已落定可见消息数，tab 徽章）；批次落定线头后发布 `chat:_:branch` phase `head` 轻帧（chat_id + 线 id）作为计数刷新触发（per-turn completed 帧先于 settle 发布，直接刷新会竞态锁死旧计数）；`chat:_:line:keys` RPC 移除——前端不再持有闭包状态，live 帧凭 `branch_ids` 盖章（turn 系帧经 turn feed 的 `branch_id`）在入口过滤，无归属帧保持可见防流式闪烁；chatCache 按 (chat, view) 键控；loadOlder 零可见页跳跃、viewHasOlder 门控、空视图自动补载 watcher 一并删除。
- **v0.75**（2026-09-16）：**cite message（@消息id 引用注入）**——chat `cite.go`：外发用户消息中的 `@<32位hex消息id>` token 全局解析（跨 chat/branch，去重保序、上限 8 条、单条 8 KiB UTF-8 安全截断），只取 messages 表可见文本（tool call/thinking 在 message_blocks 结构上不可达），组装标注段统一注入 user query 正前方（三种 prompt 模式一致），跨 chat 标注来源、未找到明确标注 unavailable；hindsight recall 仍用原始消息。前端可见消息 hover 出现引用按钮 = 复制 token + 追加当前 chat 输入框草稿。
- **v0.74**（2026-09-16）：**file-service 文件变更监听 + 打开文件自动/手动刷新**——`file:_:watch/unwatch`（watcher id 引用计数 + 120s TTL + 60s 续约）；目录级 fsnotify（原子保存/删除重建覆盖）+ 300ms 防抖 + 30s 巡检汇入同一 verify，digest 真变才广播 `file:_:changed`，事件路径先作废 (size,mtime)→sha256 共享缓存（粗 mtime 粒度文件系统）；hash/resolve 共用该缓存。前端 files：打开即 watch + 订阅事件重读（保留滚动、PDF 重挂）、续约 digest 漂移兜底、删除 notice、chrome 手动刷新 action。
- **v0.73**（2026-09-16）：**launcher 实例契约 + files 文件夹 pin 成为启动器**——`DockInstance.clickCreates` + `create(fromInstanceId?)` + launcher 限定的 `remove` hover ×（§8.7）；files 文件夹 pin = launcher（点击新开实例、初始 dir = pin 时刻目录、可重复开）；files 文件列表跟随打开文件定位目录。

- **v0.72**（2026-09-16）：**files 实例状态迁入 instance-store + 文件列表开关收进 pane chrome**——实例注册表/视图状态从 localStorage 迁至 instance-store（pin 跨重启/浏览器/机器保留，`instance-store:files:*` mailbox 跨浏览器实时同步，重连全量对账，误剪枝自愈）；文件列表 overlay 开关改为 pane chrome action（默认打开）。
- **v0.71**（2026-09-14）：**pdfpage 自动切边 + 三档分辨率**——服务端 convert fuzz 5% 白边裁切（alpha 先压平；病态裁切回退整页），响应带 `image_width`/`image_height`，缓存文件名带尺寸后缀；前端可见页 1x→2x→3x 顺序升档、升档失败静默保低档。
- **v0.70**（2026-09-14）：**file-service PDF 逐页栅格化（pdfpage）+ 二进制编码暂缓**——新增 RPC `file:_:pdfpage {path, page, scale}`：mutool draw → ImageMagick WebP（q80，超 700KB 自动降质守 1 MiB 帧上限），scale 钳 [0.25, 3]、像素 ≤24M，同 key 渲染去重（并发 2、超时 120s）；磁盘 LRU 缓存 `<data>/pdf-pages/`（key=path+size+mtime+page+dpi，1 GiB 预算，命中刷新时钟，淘汰至 80%）；响应带 pages/mtime/页尺寸（pt）供前端布局与缓存键。前端 viewer.files 新增 PDF 预览：双档分辨率（1x 先上屏、可见页升 2x）、相邻 ±2 页低档预取、IntersectionObserver 视口加载、模块级 LRU（blob URL，512 MiB）。§16-12 记录总线二进制编码（MessagePack over WS binary frame）暂缓及触发条件。
- **v0.66**（2026-09-07）：**分支 = 纯 context 分区 + 手动归档**——分支不再绑定属主角色，branch_id 派发的角色选择与主线一致（显式 role_ids 或 LLM 路由、可多 role、force_new/parallel 生效），每 role 续接自己的 role × branch session lane，fresh 时以分支 lineage 建 context（开分支 = 带 lineage 的新 chat）；新增 `branches:archive` 不合并直接归档（archive-only 行无 merge_message_id，不进入任何线的 lineage；unarchive 保留不实现）；merge-confirm 分支目标摘要钉给目标线最新 role；前端分支上 composer 与主线完全一致，分支条加「归档」按钮。
- **v0.65**（2026-09-07）：**分支条交互修订 + 空分支首轮角色选择生效**——分支条改单击单选、Ctrl/⌘+点击多选（多选集合=合并选择），「全部」仅查看不参与合并；排序定稿为全部→主线→分支→已归档；空分支首轮派发携带 composer 的 role_ids（显式选择跳过 LLM 路由、首轮定属主），非空分支续接时角色选择器置灰提示属主固定，「发送到」标注区分续接/首轮。
- **v0.64**（2026-09-06）：**分支 fork 点 + turn 父链 + 多选合并（分支 DAG 化）**——`turns.prev_turn_id` 父链盖章（分支首轮指向 fork turn）；`branches` 新增 `fork_turn_id`/`parent_branch_id`（任意活跃线任意 turn 可分叉，多级 DAG；归档线不可再分叉）与 `merged_into_branch_id`（空 = 主线）；`branches:create` 支持 `from_turn_id`，默认名 `分支NN`；合并新增 `target_branch_id`（含主线合主线、否则合进最先点选分支；摘要送入目标线、源分支归档）；context 构建改 lineage 口径（本线 + fork 父链截止 fork turn + 递归并入 merged_into 分支，按时间交错，预算规则不变）；前端分叉按钮上移到 turn 盒顶条，分支条 tab 多选即合并选择。
- **v0.63**（2026-09-05）：**命名分支 + 合并回主线**——分支独立持久化（`branches` 表 + `turns.branch_id` 盖章），dispatch 新增 `branch_id`（续接/首轮 fresh），匿名 parallel 自动建分支；新增 `branches:create/patch/delete/merge/merge-confirm` 与 `chat:_:branch` feed；合并 = LLM 可编辑摘要（含分支间冲突节）→ 确认送入主线 + 归档（记录 cutoff turn 与 merge_message_id）；前端分支条（主线/分支/全部/已归档/＋/合并）取代 lane 条。
- **v0.62**（2026-09-03）：**chat 记忆写入（retain）**——每条可见消息异步 retain 到 Chat 级 Hindsight bank（用户消息在 dispatch 时、assistant 消息在 turn 完成时），`async:false` 同步抽取 + 真实 RFC3339 时间戳 + provider/role/message id 元数据；首次 retain 前 PATCH bank 关 auto-consolidation（单 worker daemon 防卡死）；失败仅记日志。配置 `hindsight.retain_enabled`（默认 true）/`retain_timeout_seconds`（默认 30）。
- **v0.61**（2026-09-03）：**排队消息可取消/可原位编辑**——新增 `chat:_:queued-cancel`（摘队列条目 + 删 user 消息行 + 墓碑帧）与 `chat:_:queued-update`（原位改文本、位置不变），已开始执行回 `not_queued`；`chats:list` 新增 `queued_messages` 快照，新增 `chat:_:queue` 全量 feed；前端 query box 顶条加 queued chip（两次点击取消）+ 铅笔编辑（载入 composer，发送即原位更新）。
- **v0.60**（2026-09-02）：**codex model/list 协议适配 + 模型手动输入**——codex ≥0.151 的 `model/list` 结果字段 `models` 改名 `data`，解析只认新键（不向后兼容，协议漂移以 catalog refresh 错误形式暴露，不再静默吃空表）；chat-manager 的 Model 选择器支持手动输入（RoutesPanel 的 TextSelect 新增 `allow-custom` 自由文本行，RolesPanel 候选构造器改 input+datalist），catalog 发现失败时仍可手填模型名。
- **v0.53**（2026-08-23）：**LLM HTTP 可观测性 + 容器接入**——HTTP 配置增 expose（loopback/LAN+container）；每个 completion 记录 request ID、原始/实际上游 body、完整状态与有界返回，Hindsight/infod/gaokao/voice-service 统一改走 Viewer 18731。
- **v0.52**（2026-08-23）：**LLM 本机统一 HTTP 接口**——新增 `plugins.llm.http` 热配置、`llm:_:http:configure/status` 与 loopback OpenAI-compatible `/v1/chat/completions|models` facade；HTTP 调用强制使用 active model，让 Viewer 和同机外部应用共享一次模型切换。
- **v0.51**（2026-08-22）：**语音对话历史协议化**——assistant 历史轮次改存规范化 `{"say","entry_id"}` JSON（修复纯文本历史带偏模型、第二轮起不再输出 JSON 导致条目不派发的问题）；摘要压缩对 assistant 轮次解包取朗读文本。
- **v0.50**（2026-08-22）：**语音控制可观测性 + prompt 模板可配置**——交互日志（100 条内存 ring，retained mailbox `voice-control:_:log` 全量镜像 + 快照/清空 RPC，command RPC 新增 `phase` 字段）；系统/摘要 prompt 模板存 config-store `plugins.voice-control` 逐调用重读（空值回退内置默认），`voice-control:_:prompt` 返回模板/默认/会话状态/渲染预览；voice-control 前端新增 singleton debug pane（日志/Prompt/功能目录三 tab）。
- **v0.49**（2026-08-22）：**语音对话化 + catalog 频道名修复**——catalog mailbox 改三段频道名 `voice-catalog:_:<plugin>`（v0.48 两段名被 kernel `invalid_channel` 拒绝、目录恒空）；`voice-control:_:command` 升级为连续语音对话（LLM 输出 `{"say","entry_id"}`：直答或派发条目，prompt = 系统规则 + 目录 + 摘要 + 最近轮次）；per-session 对话历史 + running summary 压缩（字符预算 3000、恒留最新 4 条、硬顶 40 条，enable 切换重置）；`llm:_:complete` 新增 `extra_body` 透传（voice 调用带 `enable_thinking=false`）。
- **v0.48**（2026-08-21）：**语音控制全局化 + LLM 转发层**——新增 core plugins `llm`（C6：纯转发 RPC `llm:_:complete` + `plugins.llm` 配置 + 设置 pane + 一次性迁移）与 `voice-control`（C7）；§8.11 重写为 shell 全局连续 loop（Dock-foot 通用 `createDockActions` 扩展点、`voice-catalog:*` retained mailbox 发现、`entry.channel` invoke 契约、`voice-fx` retained mailbox 口述交接、`chat:_:turn` 主动播报）；chat 侧命令相移除、口述/确认回路保留下沉；composer 耳机按钮删除；v0.47 pane 级命令控制器废弃。
- **v0.1**（2026-08-12）：初版。三层结构、Event+Mailbox 双原语、"逻辑隔离默认"进程模型。
- **v0.59**（2026-08-27）：chat 折叠口径放宽（A.7）+ 浮动放回不再顶替（§8.7）：第一级 `Tools ×N` 分组计入 thinking/error 等全部小灰行活动，仅正文文本打断；`dockFloating` 平铺模式叶端追加新 tile（末位空 tile 直接填入），自由模式替换 active pane，不再走 `openInstance` 顶替现有内容。
- **v0.58**（2026-08-27）：输入会话从 pane 组件生命周期提升为全局持久化注册表：草稿/目标/角色/一次性选项/pin 偏好落 localStorage，插件级 send adapter 允许 pane 关闭后继续发送；voice 录音不随组件卸载取消，抬头栏可 stop/send，send 严格等待 final/refine；Composer 支持 pin 与失焦缩成右下角 overlay。
- **v0.57**（2026-08-27）：工具活动两层折叠与语义化详情（A.7）：连续 ≥3 条工具项折成稳定 `Tools ×N` 第一层，逐项为第二层；摘要/详情分别限长并按命令、路径、输入、输出、diff 等字段呈现；ACP 嵌套 content 正规化，Codex command lifecycle 按 item id 聚合为单 block。
- **v0.56**（2026-08-27）：四模式平铺与 workspace 共享 pane chrome（§8.7/§8.8）：自适应主次长边递归二分、横向等宽、纵向等高、自由 split tree；算法布局统一叶端追加并隐藏物理 split/resize，自由布局保留手动分割；active tile 高亮，pane 内容可向树根/叶端逐格移动；浮动层继续脱离 tiling。
- **v0.55**（2026-08-25）：外部插件入口可见性改为 `plugins:_:assets` ∩ `plugins:_:list` 交集（§8.6 规则 3b），死插件残留资产不再复活 Dock 入口；supervisor 新增启动无主资产清扫（30s 稳定窗后回收既未注册也不在线的资产条目，§14.3）。
- **v0.2**（2026-08-12）：微内核化；RPC 升为一等原语；传输统一（单 WS）；by-reference 数据面；渲染只在浏览器、view 为前端模块+后端 runtime。
- **v0.3**（2026-08-12）：插件 I/O 固定契约（slots/emits，bindings 只存 slot→source 映射，删除 action）；内核纯化（config/instance-store/file/gateway 降为 core plugins，内核仅 broker+supervisor）；传输层定为 WebSocket 单一栈；自动化引擎定位为 core plugin。
- **v0.4**（2026-08-12）：前端插件机制定稿——浏览器内四层、instance 挂载生命周期（PluginPaneHost + 懒加载组件 + instance ctx + 自动清理）、两阶段加载（A: build-time `import.meta.glob` + code-split 懒加载；B: 运行时 ESM + import map 共享依赖单例）；否决 Module Federation 与 iframe 插件容器。
- **v0.5**（2026-08-12）：新增 §14 插件包格式与开发流程——目录包（plugin.json + backend + frontend + dist）、双 SDK（Python/TS）+ 模板 repo、external 加载（注册表路径 + gateway 资产挂载 + import map）、standalone attach 调试模式（WS 传输的红利）、插件自 venv 与 hello 版本校验。
- **v0.6**（2026-08-12）：动态注册定稿——后端注册即 `hello` 握手（断开即注销）；前端事件驱动运行时加载（§8.6）：订阅 `plugins:list` mailbox → `import(url)` → `activate(ctx)`；热更新靠 bundle URL hash；逻辑卸载物理不卸载；未知 type pane 排队补挂。
- **v0.7**（2026-08-12）：`hello` 内联完整 manifest（standalone attach / 远程场景下内核无 plugin.json 文件，注册路径统一为一条）；前端资产改走内容寻址资产库（注册时复制进 `~/.view/plugin-assets/<id>/<hash>/`，shell 只认 gateway 同源 URL）；新增 §14.6 远程插件预留（增量仅 wss 认证 + 资产上传 + `managed:false`）。
- **v0.8**（2026-08-12）：前端资产统一为 **WS push**——所有插件 hello 后经总线 RPC `gateway:assets:push` 主动 push bundle（base64，几 MB 一次），gateway 不读插件目录，本地/远程/standalone 同一机制；内核只路由不碰资产；资产定为 §6.2 by-reference 原则的刻意例外（broker 对资产 RPC 放宽帧上限）；gateway 维护 `plugins:assets` mailbox；远程插件增量缩减为认证 + `managed:false` 两项。
- **v0.9**（2026-08-12）：新增附录 A 现状功能清单与插件映射（迁移作战地图）。
- **v0.10**（2026-08-12）：新增 bus-inspector 调试插件（A.10）：broker **monitor 订阅**特权原语（§5.3，manifest capability `bus:monitor`，捕获含 RPC 在内的全部帧、排除自身防回声）、默认 5000 条 ring buffer、filter（channel glob/类型/origin/trace/payload 文本）、暂停不清流、不自动滚动、超量降采样；排期 Phase 2 与 terminal 同批。
- **v0.11**（2026-08-12）：**订阅完全开放**——删除 monitor 特权与 `bus:monitor` capability（v0.10 引入即废），任何插件可订阅任意 channel pattern 含 RPC 帧与 `>` 全量，无权限层；防回声改消费者客户端过滤；跨插件联动定为一等用法；框架不做插件依赖管理（§2 non-goal + §14.5，作者声明用户安装）；内核发布插件生命周期事件 `plugins:{id}:lifecycle`（§4.1）；broker 定位明确为 **NATS Core + replay window**（每 channel/mailbox 保留有限历史的有状态便利，不上 JetStream 级持久流）。
- **v0.12**（2026-08-12）：**砍掉 broker 事件历史**（replay window 引入即废）——逐 use case 检查后每个场景都有更好归属：迟到状态→mailbox 最新值；重连/重开→§8.3 "RPC 快照 + live delta"；chat 历史→插件 DB；terminal 回滚→PTY ring；调试→bus-inspector ring。broker 退回极简（路由 + mailbox 最新值表），无 retention 策略/配置面/内存增长；定位修正为 **NATS Core + retained mailbox**；§16-7 待决议勾掉。
- **v0.13**（2026-08-12）：**instance config → instance state**：状态驱动行为（同代码同 slot，不同 state 不同 behavior）；configuration 专指 C1 全局配置，三层定为 manifest / instance state（C2）/ view state（F6）。**插件后端语言无关化**：启动 ABI = 固定 cmdline 契约——入口为可执行 `backend/run`，supervisor 注入固定参数 `--kernel-ws ws://...`（当前仅此一项，按需再扩）；manifest 删 `process.command`（§11）；Python SDK 降为便利非必需，任何语言实现 §5 协议即可；standalone attach 用同一组参数手动传（§14.4）。
- **v0.14**（2026-08-12）：**runtime instancing 双模式**（§9，manifest `process.instancing`）：`shared`（默认，轻量插件单进程托管）/ `per-instance`（每 runtime instance 一进程；chat 采用——**每 chat 一进程**，崩溃隔离到 chat 粒度，channel 天然 per-process）。**worker 概念删除**：instance 进程即 worker（按需拉起、turn 进行中永不闲置杀、完成且闲置超时回收、Viewer 关闭不影响）；旧 DB 任务队列 + lease + pid handover 整套废弃；DB 并发按数据归属解决（每 instance 的数据只由自己的进程写）。状态三层改**四层**：manifest / plugin config（C1，插件级）/ instance state（C2+插件 DB，instance 级）/ view state（F6）。启动 ABI 加 `--instance-id` + **恢复契约**（凭 id 加载 state 恢复 cwd/sessions/续跑 turn）；cmdline 参数全框架统一。§16-4 定**存活重连**、§16-9 定**插件负责状态清理**——勾掉两条待决议。
- **v0.15**（2026-08-12）：**instancing 双模式从框架删除**（v0.14 引入即废）——框架不区分进程↔instance 映射，下沉为插件内部实现：supervisor 每插件只拉起一个 `backend/run`（ABI 回到单参数 `--kernel-ws`）；manifest 删 `instancing` 字段；插件可自行 spawn 子进程各自连内核 hello（hello 加可选 `instance_id` 信息字段，§5.3），子进程生命周期/传参/恢复均为插件内部 ABI；instance 唯一性/选举为插件侧模式（本地 PID 管理或总线 command 探测）；worker 删除、状态四层、§16-4/§16-9 结论保留（重新归类为 chat 插件内部设计）。
- **v0.16**（2026-08-12）：**supervisor 下放为 core plugin** `viewer.supervisor`（C0）——内核只剩 WS 端点 + broker（publish 路由 + mailbox retained）+ 连接注册表（`plugins:list` + lifecycle 事件）+ 唯一 autostart（拉起并重生 supervisor 一个进程，bootstrap 最小代价）；boot 序列：内核 → supervisor → C1-C4 + 功能插件；插件管理 RPC 归属 C0（§16-12 敲定）。**RPC 定为 inbox 约定**（§5.3）：broker 无 RPC 路由子系统，请求/响应/取消/超时/错误全是 publish 之上的约定（`_inbox:{conn}:{corr}` reply channel），帧类型收敛为 5 种（hello/publish/set/subscribe/unsubscribe）；§16-3 敲定（超时 client-side 30s 可配、错误=payload 约定字段、cancel=带 corr 普通消息）。K2 从内核 Services 清单删除，内核只剩 K1。

- **v0.17**（2026-08-12）：**Event vs State 发布准则定稿**（§5.6）——每条总线消息先归类：State（"现在是什么"：instance status / online / cwd / 配置当前值）走 mailbox `set` **完整自包含值**，订阅即得当前值 + 后续替换，消费者永不需为 state 发 RPC；Event（"发生了什么"：chat 消息 / terminal 输出 / turn 进度）走普通 publish 无留存，历史一律走生产者 source of truth + **显式分页 RPC 快照**（`before_id`+`limit`）+ live event。三条禁止：mailbox 发 partial/delta；event 依赖上一条才能解读；"读上一条总线消息"式隐式取数。§5.5 `set` 语义定为整体替换，**broker 删除 delta 合并**（replace 是唯一动作，broker 再简化）；§4 重同步表述、§8.3 挂载取数、附录 A.4 terminal 存储同步更新。
- **v0.18**（2026-08-12）：**协议三件套定稿**——§16-1 channel 语法（§5.2）：冒号分隔、**前三层语义固定** `plugin:instance:message`、第四层起自由 grouping；`*` 单字段通配（任意层）+ **pattern 前缀隐式全匹配**（pattern 字段数少于 channel 时尾部默认全匹配）+ `>` 匹配总线全部；插件级无 instance 的 channel 用保留实例名 `_`，`_` 前缀为框架保留命名空间（`_inbox:*`）；正文 channel 写法统一（`plugins:_:list`、`plugins:_:assets`、`config:_:get/set`、`gateway:_:assets:push`、`chat:_:active` 等）。§16-2 payload **partial 校验**：envelope/hello（内联 manifest）等协议元信息强校验（Pydantic / JSON Schema 皆可），payload 本体任意 JSON 不校验，slot/emit 类型声明为标注性。§16-3 补充确认：错误不需要专门 channel/订阅机制。§16-11 多机**暂缓**（当前只考虑单机 localhost）。§16-13 版本策略定**不向后兼容**：hello 协议版本严格相等、不等即拒连；schema/存储变更走一次性迁移，丢了重来可接受。待决议剩余 3 条（16-5 file-service 收紧、16-6 agent service 归属、16-10 类型单一来源）。
- **v0.19**（2026-08-12）：**Phase 0 开工**——§16 待决议清单清理（已敲定条目移出，剩 16-5 file-service 收紧 / 16-6 agent service 归属 / 16-10 类型单一来源 + 16-11 多机暂缓）；新建 **`docs/plugin-protocol.md`** 线路级协议规范草案 v0.1（**未冻结**，评审后冻结再写码）：连接拓扑、5 帧 JSON schema（hello 含 client 生成 `conn`、成功无 ack、失败用 WS close code 4001/4002/4003/4009）、channel 匹配算法形式化（前缀隐式全匹配）、mailbox replace-only + 订阅原子交接、RPC inbox payload 契约（`_reply_to`/`_corr`/`ok`/`error`/`_cancel`、30s 超时）、`_conn:{conn}:error` 协议错误通知 mailbox、背压（出站队列 1000 丢新帧）、心跳 ping/pong 30s×2、五张组件交换时序图。
- **v0.20**（2026-08-13）：**分发形态定稿（§17）**——核心集（内核 + core plugins + 前端 embed）用 Go 实现为单一静态二进制；外挂插件维持独立进程连总线、语言无关；核心集进程模型改为单进程 goroutine 插件（编译期 registry、panic 隔离到插件粒度）；数据库访问定 ORM（GORM + modernc.org/sqlite 纯 Go 驱动），禁止裸 SQL；Python 栈转协议参考实现，`next-go/` 为新主线，测试套件作迁移期验收标准。
- **v0.21**（2026-08-13）：**file-service 目录列表定稿**——新增 RPC `file:_:list`：输入 `{path}`（与 resolve 同一解析语义），输出 `{path, entries[]}`；entry 字段对齐生产版 FileEntry（name/path/type(file|directory|symlink|other)/size/mtime/mime/is_dir/is_symlink/link_target）；排序 = 目录优先 + name 字典序；一次性全量返回不分页；隐藏文件过滤归 file-service 插件配置。用途：viewer.files 文件树（A.5）的唯一取数通道。
- **v0.22**（2026-08-13）：**chat 数据面与 provider 面定稿**——数据面三层：`turn_events`（append-only raw 帧全量，per-turn seq，过滤前落库）→ `message_blocks`（归一化解析块单独存，event_id 回指）→ `messages`（用户可见文本视图）；接力 = 插件内顺序执行即最终形态；provider = hermes + codex-app-server 唯二（codex-acp 不移植，opencode 暂不实现）；历史迁移 `super_workspace_messages.raw_json` 幂等迁入 `turn_events`。
- **v0.23**（2026-08-13）：**agent 实现拆为独立 headless 插件族**——`viewer.agent-hermes`（ACP）/ `viewer.agent-codex`（app-server）/ `viewer.agent-opencode`（ACP，新建）；统一契约：RPC `start`/`prompt`（ack 异步）/`cancel` + 事件 `event`（seq/kind/raw_json/block 同帧）/`turn-ended` + retained mailbox `catalog`；chat 瘦身为纯编排，经 C1 `plugins.viewer-chat.agents` 映射发现并聚合 catalog；profile = routing policy（既有模型），role 挂 policy，turn 开始按序解析 candidates，`auto_failover` 接回；`role.provider/model` 降为迁移输入；opencode 转为新建（ACP 第二租户）；§16-6 敲定。
- **v0.25**（2026-08-14）：**pane chrome 注册机制**（§8.8）——移植老版 paneToolbar 到插件契约：`ctx.setChrome` 注册 title/status/actions/controls，shell title bar 统一渲染，插件禁自渲染标题栏；ChatPane 拆除内部 header 改用 chrome（标题 = chat 名，config 按钮 → chat-manager）。chat dock 实例收窄为 pinned ∪ 已开。
- **v0.26**（2026-08-14）：**dock 自动展开**（§8.8）——默认纯图标窄条，hover ≥500ms 展开显示条目名，移出收回；无开关不持久化。
- **v0.27**（2026-08-14）：**dock overlay 展开 + 设置入口 + 管理面板版式统一**（§8.8/§8.9）——dock 展开改 overlay（右侧 workspace 不再 reflow），悬停延迟可配（localStorage）；dock 底部连接指示移除、原位换设置按钮；管理面板统一 master-detail（左窄 list 只显名字 + 固定新建按钮，动作归右栏 configuration）；路由编辑器去 select 化（label + 可点击文本弹菜单、分割线中央"+"插入、拖拽排序、底部整体 JSON 预览）。
- **v0.28**（2026-08-14）：**viewer.voice 契约定稿**（A.8）——音频经总线传输（base64 chunk publish）、文字经总线事件回传（ready/partial/final…）；后端插件只做外部 voice-service 的 WS relay（C1 注入 service_ws/model/language；内嵌 ASR 后端不移植）；前端 voice 插件无 pane（store + 按钮），chat composer 直接 import 引用；录音安全上限 10 分钟。
- **v0.29**（2026-08-14）：**voice 前端降级**（A.8）——后端 voice 插件缺席时（`plugins:_:list` 探测），composer 麦克风按钮置灰禁用，chat 其余功能不受影响；总线重连后重新探测。
- **v0.40**（2026-08-19）：**chat 渲染窗口 + 流式批刷**（A.7）——常驻 DOM 封顶 300 条消息（常量可调），超窗按页驱逐：流式/向下追赶驱逐顶部（scrollTop 高度差补偿），向上深读驱逐底部，驱逐页经既有 before/after 游标透明重拉；手动上滑超 1.5 屏 detach（越窗 live 帧跳过合并 + 「跳到最新」横条），滚到底部逐页追赶至 reattach，跳最新/detached 发消息走全新最新页加载（增量刷新 3 页上限闭合不了深度 detach 缺口）；message/block 帧 100ms 批刷（id 键控 Map 合并，发送回显即时），timeline/回写/markdown 频次封顶，mermaid 维持 500ms 节流。
- **v0.46**（2026-08-21）：**dispatch router 走共享 LLM helper + 失败落日志**——`routeWithLLM` 改调 `chatCompletion`（endpoint 归一化补 `/chat/completions`），修复配置为 `…/v1` 形式时 router 裸 POST 根路径必 404 的「不指定模型必失败」；router 失败写 slog.Warn 到 viewerd.log。
- **v0.47**（2026-08-21）：**语音命令 slice 1（§8.11 Voice Actions）**——`chat:_:voice:command` RPC（LLM 意图解析 → 两级条目 open_instance/action → say 口语行 + effects），read-latest 可朗读摘要改写；前端语音命令按钮（Ctrl+Shift+M）、静音端点检测（`voice/silence.ts`）、SpeechSynthesis 朗读（`voice/speak.ts`）、口述确认回路（发送/取消本地匹配）；`voice:_:start` 的 `llm_refine` 支持按调用覆盖。
- **v0.45**（2026-08-21）：**chat LLM 配置库 + dispatch 超时修复**——模型 tab 改 master-detail（`llm_profiles` 配置库 + `llm` active + `timeout_seconds`）；共享 `http.Client` 30s 硬顶移除，router/summary/hindsight 各自 ctx 限时。
- **v0.44**（2026-08-21）：**计划重启可取消 + 前端状态可见 + Dock flat 化**——①`DELETE /api/admin/schedule-restart`：armed/building/failed 归位 `none`（幂等；构建中取消则构建跑完但不武装，building→armed/failed 转换改 CAS）；agent HTTP 闭环 POST/GET/DELETE。②Settings「空闲时重启」改 toggle 实时反映 GET 状态（5s 轮询），building/armed 点击即取消，状态行常显四态。③Dock 底部计划重启指示器（15s 轮询，warning/danger 色图标，点击开 Settings）。④Dock 侧边栏阴影移除（flat 风格）。
- **v0.43**（2026-08-20）：**计划重启带构建 + shell 浮动层**——①`schedule-restart` 取代 v0.42 纯武装语义：POST 先跑后台 release build（共用 buildMu 守卫，冲突 409），成功才武装等空闲看门狗，失败落 `failed` 不武装；新增 `GET /api/admin/schedule-restart`（none/building/armed/failed），前端失败即停等并提示日志，`failed` 可重新 POST。②浮动层：pane 抬头浮动按钮将内容提出 split 树（`floatPane`），浮动面板支持标题栏拖动、右下角拉伸、点击置顶（z 序）、放回布局（`dockFloating` 走 `openInstance`）、关闭；`openInstance`/`isUidOpen` 覆盖浮动层（Dock 点击已浮动实例 = 置顶）。
- **v0.42**（2026-08-20）：**Dock 去按钮化 + 计划重启 + 构建时间戳**——①dock 条目 hover pin/终止按钮移除，实例动作归 pane chrome（§8.7/§8.8）：singleton 条目无条件常驻（`viewer.dock.singletonPinned.v1.*` 废弃），`DockProvider.remove` 删除；terminal 终止 = chrome danger action（杀 PTY + 关 pane，plain close 只摘 pane、实例保留可回看 scrollback），files 沿用 pin+关闭剪枝。②C4 新增 `POST /api/admin/schedule-restart`：一次性武装延迟重启，watchdog 5s 轮询空闲（chat 无 running turn + voice 无活动 relay）即走 v0.34 优雅重启；voice 新增 `voice:_:sessions` RPC；armed 标志纯内存，不设取消。③vite `define` 注入 `__BUILD_TIME__`，dock 底部展开时显示本地 "YYYY-MM-DD HH:mm"。
- **v0.38**（2026-08-17）：**RPC no_route fail-fast + 丢帧可追查**（§5.3）——请求帧零订阅者时 broker 合成 `no_route` 错误响应立即回 `_reply_to`（此前调用方干等 30s 客户端超时；重启竞态兜底，非路由子系统，普通事件仍静默丢弃）；慢消费者丢弃带 `_corr` 帧逐条 WARN。
- **v0.34**（2026-08-15）：**gateway admin restart 定稿**（§10 C4）——http-gateway 暴露 `POST /api/admin/restart`：单二进制优雅自重启（spawn 同参数新进程 + `--wait-pid <self>` 等旧 pid 消失再 bind + Setsid + 日志转 `/tmp/viewerd.log`，500ms 后 SIGTERM 自关走排空路径）；spawn 失败返回 500 且旧进程继续运行；`--wait-pid` 上限 30s。dev 单二进制获得与 deploy/supervisor 等价的开发重启路径。
- **v0.35**（2026-08-16）：**agent catalog 协议发现 + 缓存刷新**——hermes/opencode catalog 从 config.yaml 扫描/硬编码改为 ACP 协议枚举（hermes `session/new.models` = SessionModelState `provider:model`，opencode `session/new.configOptions` 的 select 型 `model` 项 = `provider/model`），codex 沿用 app-server `model/list`；统一 `agentdriver.CatalogCache`（启动静态 fallback + 后台即时/30 分钟周期刷新 + 失败保留旧值 + 发现成功重发 retained mailbox）；新增 `<agent-plugin>:_:catalog-refresh` RPC；opencode `start` 经 `session/set_config_option` 落地模型强制（agent 校验失败即 start 失败）；C1 catalog override 语义不变。
- **v0.37**（2026-08-16）：**ACP 权限自动批准 + 一次性新会话开关 + 构建并重启**——①ACP 客户端（`internal/acp`）应答 agent→client 请求：`session/request_permission` 一律自动批准（优先 `allow_always`，否则第一个 allow 类选项；viewer 无审批 UI，用户裁决全部放行），未实现方法立即回 `-32601`（此前一律无应答，agent 侧干等 60s 超时）；②`chat:_:dispatch`（A.7 send-message）增加一次性 `force_new_session`：跳过内存 runtime 复用与 `role_sessions` 恢复强制新建 agent session（旧 session 常驻不回收，v0.24 裁决不变），前端 composer 加一次性图标开关（发出自动复位）；③C4 增加 `POST /api/admin/build-restart`：后台运行 `web/build-release.sh`（构建期服务不中断），成功才走 v0.34 优雅重启，失败只记 `/tmp/viewerd-build.log`；dock 设置菜单加「构建并重启」按钮（两阶段轮询：先等下线再等恢复）。
- **v0.36**（2026-08-16）：**catalog 发现改按需（v0.35 的 30 分钟周期刷新废除）**——`CatalogCache.StartLoop` 改 `StartOnce`（启动一次性后台发现，无 ticker）；chat 新增 `chat:_:agent-catalog-refresh` RPC：并行扇出各 agent 插件的 `<plugin>:_:catalog-refresh`，成功响应并入聚合 catalog 后按 `agent-catalog` 同构返回，失败保留旧值；前端 chat-manager Roles/Routes 面板 load 时调用该 RPC（打开面板即触发一次协议发现，修改配置后及时生效）。
- **v0.33**（2026-08-15）：**仓库结构定稿（Go 主线落地）**——Python 参考实现（`next/`）与 `next-go/` 目录删除；Go 主线（`cmd/`、`internal/`、`web/`、`examples/`、`scripts/`）上移至仓库根，单一 Go module（`viewer`）自根构建；SDK 按语言归入 `sdk/{go,python,ts}`；前端在 `frontend/`。测试即规格：`scripts/smoke_*.py`（Python SDK 黑盒）+ `sdk/ts` vitest 直接验证 Go 内核（`VIEWER_KERNEL_BIN` 可覆盖）。
- **v0.32**（2026-08-15）：**chat 前端会话缓存定稿**（A.7）——ChatPane 卸载后已加载历史存模块级缓存（LRU 24 聊天，每聊天 messages ≤2000 / blocks ≤4000，超限丢最老半页重置上翻游标）；重开秒渲染 + 增量合并：`chats:list` include_messages 加 `after`/`after_id`（复合游标含边界，边界行重拉以最终文本替换流式中的缓存副本，升序 + `has_more` 前端循环取完），blocks 按缓存内最大 `occurred_at` 增量取；按 id 去重/替换，聊天删除逐出缓存；重复打开无新消息 ≈16 KiB，已加载老页零流量。
- **v0.31**（2026-08-15）：**chat 历史懒加载定稿**（A.7）——对齐生产版最新优先 + 向上翻页：`chats:list` include_messages 加 `before`/`before_id`/`limit`（复合游标 `(created_at, id)` 严格小于 + `has_more`），`blocks:list` 加 `after`/`before` 时间窗（按已加载消息跨度分窗，零缺口零重复）；前端首屏只加载最新一页 + 覆盖窗 blocks 并滚到底，滚动到顶触发更早页（DOM 高度差恢复滚动位置，顶部显示加载/尽头指示），激活/聊天变更事件改 merge-refresh（不重置已加载分页、不跳滚动）。
- **v0.30**（2026-08-15）：**chat 消息时间线渲染定稿**（A.7）——blocks 数据面上总线：RPC `chat:_:blocks:list` + 事件 `chat:{id}:block`（块落库即推）；前端一 turn 一盒、消息文本段与工具活动块严格按时间交错，文本段 markdown 渲染（markdown-it + KaTeX + hljs 行号 + mermaid），工具块折叠 activity 行，盒顶 info 条；样式经 `--markdown-*`/`--syntax-*` CSS 变量主题可定制（亮/暗内置，localStorage 持久化）。
- **v0.24**（2026-08-14）：**chat 体验与 shell 语义定稿**——①agent 契约加 `turn_id` 贯穿：`start`/`prompt` payload 携带，`event`/`turn-ended` 帧 echo，chat 按 turn_id 解复用（删 session→turn 映射，同 session 连续 turn 消歧）；②**idle reap 否决**：agent 子进程常驻不自动回收（用户随时重开网页须看到原状；常用 chat 个位数，开销可忽略）；③shell 行为定稿（新增 §8.7）：`openInstance` 不再覆盖已占用 pane（聚焦/空 pane/自动 split 三级），dock singleton 条目改 pin 制（默认 pinned 常驻，可切换）；④chat 前端拆为 `chat` + `chat-manager` 两个前端插件（后者 = singleton 三 tab 管理面板：聊天/Roles/路由），后端 `viewer.chat` 保持单插件；⑤roles/routing policies 从 C1 config-store 迁入 chat 插件 DB（GORM 表，对齐生产版 `super_workspace_roles`/routing 模型），C1 收缩为纯插件级配置。

---

## 附录 A：现状功能清单与插件映射（迁移作战地图）

> 基于 2026-08-12 代码盘点：`backend/app/` 29 个模块、`main.py` 53 条路由、前端 10 个 viewer / 6 个 sidebar 面板 / 9 个 store。**每一个现状功能都有且只有一个归宿。**

### A.1 总览

| 插件 | 性质 | 现状来源（后端） | 现状来源（前端） | 迁移 Phase |
|---|---|---|---|---|
| 内核 K1 + viewer.supervisor（C0） | 内核 + core plugin | `events.py`(概念)、`restart.py`、`main.py` 的 health/admin | — | 1 |
| C1 config-store | core | `config.py`、`models.py` | `ConfigPanel.vue`（壳+sections） | 1 |
| C2 instance-store | core | （新建） | `utils/storage.ts`、`stores/layout.ts` 持久化逻辑 | 1 |
| C3 file-service | core | `files.py`（resolve/read/hash/raw）、`storage.py`、`watcher.py` | — | 1 |
| C4 http-gateway | core | `main.py`（静态资源）、`api/events.ts` 对端 | `api/client.ts`、`api/events.ts` | 1 |
| viewer.terminal | 功能 | `terminals.py`、`process_registry.py` | `TerminalViewer`、`sidebar/TerminalsPanel`、`stores/terminals.ts` | 2 |
| viewer.bus-inspector | 功能（调试） | **新增**（broker monitor 订阅 + ring buffer） | **新增**（消息表 + filter bar） | 2 |
| viewer.files | 功能 | `files.py`（preview_kind/tree/content/upload/delete/site/resolve-link） | 见 A.5 | 3 |
| viewer.git | 功能 | `git_diff.py` | `sidebar/GitPanel`、`DiffViewer` | 3 |
| viewer.chat | 功能 | super_workspace 编排 + 存储（见 A.7；agent 驱动层已拆出，v0.23；**v0.31 历史懒加载分页 + v0.32 会话缓存**） | 见 A.7 | 4 |
| viewer.agent-hermes / agent-codex / agent-opencode / agent-claude / agent-pi | 功能（headless 服务插件，无 UI，v0.23；Claude ACP 适配器，v1.51；Pi 原生 RPC，v1.27） | `hermes_acp.py` + `acp_*.py` / `codex_app_server*.py` / `opencode_*.py` / `agentclaude`（新建） / `internal/pirpc` + `agentpi`（新建） | —（无前端） | 4 |
| viewer.voice | 功能(候选 core) | `voice.py` | `VoiceTextarea`、`VoiceInputButton`、`stores/voice.ts` | 2-4 |
| layout/shell | display 层 | — | `Workspace.vue`、`SplitNode`、`stores/layout.ts`、`stores/paneToolbar.ts`、`ViewerPane→PluginPaneHost` | 1（壳）/ 5（插件化） |
| logging/共享 | 库 | `logging.py`、`identity.py` | `utils/paths.ts` | 各 Phase 随用 |

### A.2 内核自带（不插件化）

| 现状 | 归宿 |
|---|---|
| `GET /api/health`、`POST /api/admin/restart|stop`（`restart.py`） | 内核/viewer.supervisor 的 system RPC（`system:health/restart/stop`），gateway 转发 |
| `events.py` SSE hub | 概念并入 K1 broker；`/api/events` 由 gateway 单 WS 取代 |
| `logging.py` | 内核与 SDK 共享日志库 |

### A.3 Core plugins 详单

- **C0 viewer.supervisor**：`restart.py` 的进程管理逻辑 + `main.py` 的插件进程拉起职责 → 独立 core plugin；内核只保留 autostart 它一个进程的逻辑（§9）。
- **C1 config-store**：`config.py` + `models.py`（AppConfig schema）；路由 `GET/PUT /api/config`、`GET/POST /api/config/llm-provider-states(/clear)` → RPC `config:_:get/set` 等。前端 `ConfigPanel.vue` 拆为设置壳 + per-plugin section 贡献点（F2）。
- **C2 instance-store**：新建（§7.2 bindings、instance state 落点）；同时接管 `viewer.layout.v1` 的服务端持久化（若需要跨设备）——view state 仍走 F6 localStorage。
- **C3 file-service**：`files.py` 的 resolve/hash/raw 字节 + `list_directory()` 目录列表（v0.21 新增 `file:_:list` RPC：一次性全量、目录优先排序、entry 对齐 FileEntry 字段）+ PDF 逐页栅格化（v0.70 新增 `file:_:pdfpage` RPC：mutool+ImageMagick 管线、磁盘 LRU 缓存；v0.71 起白边裁切（v0.83 百分比化）+ 响应带图像尺寸）+ `storage.py` + `watcher.py`（目录变更 → 总线事件 `files:_:changed`）。by-reference 数据面（§6.2）的引用签发方（v0.87 落地：`file:_:ticket`/`ticket:resolve` + gateway `/api/files/raw`）。v1.07 增加目录树 `dirs_only` 列表、串行分片 `du` + `du:progress` + `du:cancel`、目录创建与递归删除。
- **C4 http-gateway**：单 WS 翻译器；serve 前端构建产物与内容寻址资产库（§14.3）；`plugins:_:assets` mailbox 维护者；by-reference HTTP 数据面。admin API：`POST /api/admin/restart`（v0.34 优雅自重启）、`POST /api/admin/build-restart`（v0.37 构建成功后自重启）、`POST /api/admin/schedule-restart`（v1.37：先武装并等空闲，watchdog 5s 轮询 `chat:_:chats:list` 无 running + `voice:_:sessions` 无活动后才后台构建，成功直接优雅重启，以包含等待期间 Agent 对 Viewer 的修改；构建失败落 `failed`；`GET` 同路径返回 none/building/armed/failed；`DELETE` 同路径取消/复位（armed/building/failed→none，幂等）；状态纯内存）。

- **C6 llm**：OpenAI 兼容 RPC/HTTP 转发、共享配置与 fallback；v1.43 增加 `llm.sqlite3` 独立调用/attempt 账本、流式最终 usage 提取和 `llm:_:metrics:dashboard` 聚合，不记录 prompt/response 正文或凭据。

### A.4 viewer.terminal（Phase 2，链路首验）

- 后端：`terminals.py` + `process_registry.py`；路由 `/api/terminals`（CRUD/terminate）+ `/api/terminals/{id}/ws`。
- Instance：每 terminal 一个 instance；**runtime = PTY session（插件进程内），view = TerminalViewer pane**——view/runtime 分离样板（pane 关闭 PTY 不死，重开 reconnect）。
- slots：`input`（键入）、`resize`；emits：`terminal:{id}:output`（字节流 event）、`terminal:{id}:status`（mailbox）。
- 存储：terminal 元数据 → instance-store；PTY 内容 → ring buffer（插件内存，RPC 快照源）；output 走 event（§5.6，不经 mailbox）。
- 迁移要点：per-terminal WS 消失，output 走总线 event；PTY 高频输出验证 §5.5 背压（慢消费者丢弃）策略的第一个真实场景。

### A.5 viewer.files（Phase 3）

- 后端：`files.py` 其余部分；路由 `/api/tree`、`/api/file/meta|content|text-lines|upload|delete|raw|site|resolve-link|resolve-directory-link`。
- 前端：`sidebar/FilesPanel`、`FileSidebar.vue`、`FileTree.vue`、`DirectoryPicker.vue`；**8 个 viewer**：Text / LargeText / Markdown / Csv / Image / Pdf / Html / Unsupported；`stores/files.ts`（目录+外观+主题部分）；`utils/scrollMemory.ts`。
- Instance：file-tree（sidebar 常驻 instance）+ 每预览 pane 一个 instance（type 按 preview kind）。
- slots：`cwd`（§7.2 的 CWD 联动示例）、`open-file`；emits：`files:file-opened`、`files:cwd-changed`。
- 迁移要点：① `preview_kind()` 硬编码映射 → **fileTypes 贡献点**（每 viewer 声明 extensions，registry 聚合）；② `markdownRender.ts`（highlight/KaTeX/Mermaid）上提为 F5 render service 供所有插件复用；③ HtmlViewer 的 `/api/file/site` 代理 + activation shield 模式保留；④ `stores/files.ts` god-store 拆分是本子项的主要工作量。

### A.6 viewer.git（Phase 3）

- 后端：`git_diff.py`；路由 `/api/git/status|diff|stage|revert|commit|push`（6 条）→ 全部变 RPC。
- 前端：`sidebar/GitPanel.vue`、`DiffViewer.vue`（同时注册为 `.diff/.patch` 的 fileType viewer）。
- Instance：git panel（per repo/cwd）+ diff pane。
- slots：`refresh`、`cwd`；emits：`git:status-changed`（配合 C3 watcher）。

### A.7 viewer.chat（Super Workspace，Phase 4，最重）

- 后端：Go `internal/plugins/chat/` 负责 Task/Turn/RoleSession 编排、GORM/modernc SQLite、Decision、context、summary 与 Hindsight；provider 驱动归属独立 `viewer.agent-hermes` / `viewer.agent-codex` / `viewer.agent-opencode` / `viewer.agent-pi` 插件，chat 不 import provider-specific process。
- **Pi 原生 RPC 驱动（v1.27）**：`viewer.agent-pi` 通过 `internal/pirpc` 直接运行 `pi --mode rpc`，不桥接 ACP。RoleSession 的 `session_id` 保存 `sessionFile` 并用 `switch_session` 恢复；具体模型候选经 `set_model`/`set_thinking_level` 生效，目录来自 `get_available_models`。一个用户 Turn 等到 `agent_settled` 才完成，`agent_end` 仍按原始事件保存；文本/推理 delta 不与 message end 重复，工具以 `toolCallId` 归并，bash 复用 command block，最终上下文用量在 Turn 结束前由 `get_session_stats` 归一化。扩展 UI 请求因 Viewer 无对应交互通道而自动取消；`write`/`edit` 不伪造 `file_change`，其余未映射语义保留为 `other` 和完整 `raw_json`。
- 通信：Chat 能力全部经 RPC/总线事件提供，不保留 `/api/super-workspace/*` 或独立 Agent HTTP 控制面。
- 前端：`TaskPane.vue`（多 Chat view、每视图一个 Active Task，300 条有限消息窗口；普通打开或切换 Task 直接定位最新消息，Decision 来源跳转使用一次性锚点）、`TasksPage.vue`（独立 `chat-tasks` singleton，跨 Chat 筛选与 50 条游标分页）、`TurnContent.vue`（Task 与 Decision 上下文共用的正文/activity 渲染）、`DecisionCard.vue`（内联与全局共用）、`viewInstances.ts`、`inputDispatch.ts`、`inputSessions.ts`；设置仍由 `ChatSettings.vue` 统一承载 Chats/Roles/Routes。独立 `decision-center` 前端插件承载全局 singleton、pending 优先单列表、历史状态色、badge、来源 Turn 展开与来源跳转。
- Instance：Chat view 为 multi，adapter 接受 `{chatId, initialTaskId?}` 并返回稳定 view id；`chat-tasks` 与独立插件的 `decision-center` 均为 singleton `main`。Agent runtime 移出 chat：独立 headless `viewer.agent-hermes` / `viewer.agent-codex` / `viewer.agent-opencode` / `viewer.agent-pi` 插件经统一 `start/prompt/cancel` 与事件 RPC 工作；Turn 持有 Task、Role 与 execution target，RoleSession 以 `(chat_id, task_id, role_id)` 持久化。
- slots：`tasks:create/list/get/patch/end`、`tasks:summary`、`tasks:summary-retry`、`tasks:export`、`turns:list`、`role-sessions:invalidate`、`send-message`（`task_id` 必填，可带 `continue_turn_id`）、`stop`、`queued-cancel`/`queued-update`、`draft:get/set`、`blocks:list`、`chats:list/reorder`、`decisions:list/open/context/respond/cancel`。emits：`chat:_:task`、`chat:_:turn`、`chat:_:task-summary`、`chat:_:decision`、`chat:{id}:message/block`、`chat:_:queue`。
- **消息渲染（v0.30，v0.57 工具层升级，v0.59 折叠口径）**：一 turn 一盒（user 消息独立盒；role turn 一盒），盒顶 info 条 = 角色图标+名 + 时间（+活跃态 spinner）；盒内 segments 严格按 `occurred_at` 交错——`messages` 文本段走 markdown 渲染；连续 ≥3 条小灰行活动（tool_call/tool_result/file_change/command/thinking/error）收成 `Tools ×N` 第一层（仅正文文本打断），展开后每项仍是可展开第二层。单项外层以图标+语义类型+命令/路径摘要+状态+时间显示，摘要 220 字符封顶；内层按 Command/Path/Locations/Input/Arguments/Output/Result/Changes 分区，总展示预算 9000 字符并显式标注省略，不直接渲染裸 payload JSON。markdown 管线 = markdown-it + texmath(KaTeX) + hljs（行号）+ mermaid（对齐生产版 `markdownRender.ts`）；样式 = `--markdown-*`/`--syntax-*` CSS 变量主题（亮/暗内置默认随 app theme，自定义存 localStorage `viewer.markdownTheme.v1`）。
- **Agent 本地文件链接（v1.46）**：统一 Viewer post-prompt 在每个非 Raw fresh/resumed/bridge Turn 的用户正文后注入文件链接规则，再追 Decision 协议；Agent 以 `[label](viewer-file:///absolute/path)` 呈现可供用户查看的本地文件，空格路径使用 `<...>` 包裹目标，不使用 `file://` 或相对路径。`TurnContent.vue` 只拦截该 scheme，`fileLinks.ts` 拒绝 authority、query、fragment、相对路径和非法编码；点击经 `openShellInstance` 打开 `file-viewer`，Task 与 Decision Center 共用，普通 Web 链接不变，不引入 Chat 文件数据面、目录链接或行号定位。
- **Task dispatch 与 session（v1.25）**：同一 Task 的 dispatch 串行排队，不再接受 `parallel_dispatch`，也不存在匿名或 lane 私有 runtime。RoleSession 始终归 `(chat_id, task_id, role_id)`；`new_each_run` 每次 dispatch fresh，composer 的 force-new 只影响下一次 dispatch。`continue_turn_id` 仅表示续接来源 Turn 的 Role/session，并优先于 new-each-run；它不创建匿名并行通道。
- **发送接单与 Auto Route（v1.29）**：`send-message` 的同步边界是本地接单，不是 LLM 路由完成。Auto Route 先保存并发布 user Message、写入 `status=routing` 的 OperationReceipt，再立即返回；按 Task 串行的路由 worker 保证同 Task 的发送顺序，不同 Task 可并行路由。初始回执先于 worker 启动落库，完成后推进为 `running`/`queued`，失败则更新回执并持久化 `Auto Route` error block；进程恢复将未完成的 routing 回执标为 failed，不保留无状态等待。显式 `role_ids` 不调用路由 LLM；Decision 普通回复不继承来源 Turn 的 Role/session，统一进入同一异步 Auto Route。`plugins.viewer-chat.dispatch_router` 默认 `{model:"k2.8",timeout_seconds:15,extra_body:{reasoning_effort:"none",temperature:0.6}}`，经 `llm:_:complete` 逐调用读取。
- **紧凑摘要与最近 Task context（v1.34）**：Turn、rolling Task 和 final Task Summary 只记录已完成工作及结果状态；prompt 统一要求 400 字符内、一个短段落或最多三条 bullet，仅保留对后续工作有用的文件名、决策和结果，不写未决问题、建议下一步、验证命令或结果、提交/重启状态或建议等交接信息。rolling 机制仍按精确 `source_turn_ids` 前进。fresh Context 的跨 Task 层按 `updated_at` 只读取同 Chat 最近 5 个 ended Tasks 的 completed final TaskSummary，默认 `ended_task_summary_char_budget=3000`，在候选内按正文预算取舍，不向更早 Task 回填。
- **来源 Turn 的后台进程可见性（v1.42）**：provider 的 `:_:background` 是可选能力，当前仅 Hermes 实现；Chat 不为 Codex、OpenCode 或 Pi 伪造后台状态。background block 记录来源 `turn_id`，`chat:_:background` 的 active/inactive 帧均保留该身份及进程列表，history 响应以 `background_turns` 返回当前 Task 快照。watcher 在部分进程退出、列表仍非空时也发布更新。Task 消息标题行只在对应 Agent Turn 显示后台数量，点击浮层展示命令、PID 和进程会话 ID；前端以事件更新并用 history 快照恢复，结束事件不得清除同 Task 其他 Turn 的指示。
- **Turn 可运行状态（v1.25）**：后端先设置 `activeTurn` 再发布 `phase=started`，因此收到 started 后刷新 `runningTaskTurns` 不得读到 false。Tasks 页订阅 Turn/background 事件做有界对账；Chat 插件的异步 refresh 使用 generation 丢弃旧响应，避免完成事件被较早 RPC 覆盖。
- **Decision Center 独立插件与来源上下文（v1.20，v1.30 紧凑历史与分页，v1.36 来源与摘要阅读顺序）**：`decision-center` 前端插件拥有全局 pane 与显式常驻 Dock instance，pending 数量由实例 `meta` 提供，Chat 继续拥有 Decision/Task/Turn/Message 数据和事务。Center 以 Decision event 触发更新并用 RPC 对账，另监听 retained `plugins:_:list`，Chat 就绪后重试初始加载，避免 bootstrap RPC 竞态导致空列表或计数不更新；不直接打开 SQLite，不把 event 当唯一真相源。界面为单列表，pending/dispatching 在前并保留完整回复控件，resolved/cancelled/invalid 历史默认显示带状态色的单行 disclosure，不显示 Turn 完成记录；pending 条目按“Chat/Task 来源行 → 普通字重摘要 → 可折叠来源 Turn 消息 → Decision 控件”排列，摘要与历史摘要均不加粗，来源消息和回复控件共享同一左侧竖线；展开正文不设置内部 max-height 或滚动容器，由 Center 列表统一滚动；两个分区各自提供每页 50 条的上一页/下一页游标导航，不持续追加 DOM。`decisions:context` 仅返回来源 Turn 的 user/assistant 可见消息（含触发该 Turn 的用户输入），只在展开时懒加载；前端逐条隐藏有效 marker 后合并连续 assistant 分段，再复用 `TurnContent` 并设置 `showActivities=false`，invalid 保留原文，不查询或渲染 tool call、tool result、reasoning 等 activity block。列表直接查询带 `(status,created_at,id)` 复合索引的独立 `decisions` 表，当前页 Task 标题一次批量读取，不扫描或 parse 全量消息历史。
- **Decision 行内代码边界（v1.19）**：candidate 检测与 marker parser 使用同一 inline-code masking；Markdown 行内代码中的开闭标签只是说明文本，不产生 Decision。代码围栏排除、标签独占一行、末尾约束和其他非法核心输入的拒绝规则不变。
- **Decision prompt、结束动作与 bridge（v1.18，v1.33 内置结束选项，v1.35 每轮兜底与任务化标题，v1.40 最新 pending 取代）**：Decision post-prompt 不属于 Role 的静态 initial prompt；每个非 raw Turn 在 fresh/resumed/bridge 用户正文完成后统一追加一次。`question` 是任务特定的本轮内容摘要，需点明具体工作或结果，避免“该怎么做？”等无信息量通用标题，空标题由前端回退为 Task 标题。非取消 Turn 未输出 marker 时，Chat 自动持久化 pending Decision，以 Task 精炼标题为摘要并只提供内置 `end_current_task`；没有 assistant Message 时以来源 dispatch 的用户 Message 定位，非法 marker 仍保存 invalid 与 parse warning，取消 Turn 不生成 Decision。持久化新的 pending Decision 时，Chat 在同一事务中取消同 Task 全部其他 pending Decision 并逐条发布状态更新；`dispatching`、已有历史状态和其他 Task 不变，重复 Turn 检测仍按 `source_turn_id` 幂等。因此后台任务完成唤醒等连续 Turn 只保留最新可回复 Decision，被取消项进入 cancelled 历史。平铺 marker 允许在 option 后紧跟 `option_action: end_current_task`，同一 marker 至多一个；Chat 持久化有效 Decision 时，如果 Agent 未提供结束动作，自动追加固定 `option_id=viewer-end-current-task` 的「结束当前 Task」选项，已有动作不重复；升级前的 pending Decision 在读取与回复路径由后端补同一内置动作。前端回复必须携带持久化或内置 option 的 `option_id`，后端按存储内容和固定白名单判定动作。该动作复用 `decisions:respond`，原子 resolve 当前 Decision、取消同 Task 其他 pending Decision、结束 Task 并排期 final summary，不调用 `send-message`、不新增 Turn。普通回复不续接来源 Turn 的 Role/session，而是统一进入异步 Auto Route，由 LLM 重新选择 Role。bridge 的活动高水位对已结束 Turn 使用 `ended_at`，运行中 Turn 才使用 `started_at`，因此同一 Role 上一轮自身输出不会重复注入。
- 存储：Task-first SQLite（新库，无旧 Branch/DAG 表）；`turn_events` 保存 driver 原文，`message_blocks` 保存归一化块，`messages` 保存可见文本；Tasks/Turns/RoleSessions/TurnSummaries/TaskSummaries/Decisions/ContextBuilds/OperationReceipts 同库。Hindsight bank 仅以 Chat 为边界；任务级跨 Task 信息由 completed final Task Summary 进入 fresh Context，bridge 不重复注入跨 Task 层。
- 兼容性：Task-first 正常运行时不读取旧 Branch/DAG 数据库，也不保留一次性迁移或修复工具。

### A.8 viewer.voice（语音输入，v0.28 定稿）

> 现状对应：生产版 `voice.py`（`/api/voice/ws`，三种后端 relay）+ `VoiceInputButton.vue` / `stores/voice.ts`。新版只保留 **voice-service relay** 一条链路——offline faster-whisper / whisperlivekit 内嵌后端**不移植**，ASR 一律归外部 voice-service 项目。

- **定位**：功能插件（goroutine，编译期注册），被 chat 等前端复用；无 pane、无 dock 条目。
- **总线契约**（三段式；`{rec}` = 每次录音的会话 id，插件在 start 时签发）：
  - RPC `voice:_:start` `{mime_type, llm_refine}` → `{rec_id}`：插件拨 voice-service WS，发送 start（合并 C1 配置 `plugins.viewer-voice.service_ws/model/language`，空值省略走服务端默认），随后发布 `ready` 事件。
  - publish `voice:{rec}:chunk` `{data}`：base64 音频块（MediaRecorder 250ms 一片，约 5–15KB）；插件解码转发为 WS 二进制帧。总线帧为 JSON，音频即 base64 payload（内核无帧长上限，`SetReadLimit(-1)`）。
  - publish `voice:{rec}:stop`：插件转发 stop，继续 relay 直到 final，随后关闭会话。
  - RPC `voice:_:cancel` `{rec_id}`：中止并清理（关 WS、丢弃结果）。
  - RPC `voice:_:sessions` → `{sessions: [rec_id…]}`：在途 relay 列表（v0.42，gateway 计划重启的空闲判定轮询它）。
  - emit `voice:{rec}:event` `{type: ready|processing|partial|committed|final|error, text?, message?}`：voice-service 消息的直通归一（语义对齐生产版 `_normalize_voice_service_message`）。
- **会话生命周期**：final / error / cancel 结束；单条录音设安全上限（默认 10 分钟，超时发 error 并清理）——协议安全帽，非 idle reap。
- **并发**：多 rec 并行；ASR 串行化由 voice-service 自身保证（其全局转写锁）。
- **前端**：`src/plugins/voice/`（无 components/dock）：`voiceStore`（per-composer 状态 + 分段合成，移植生产版语义）+ `VoiceInputButton.vue`（mic/hourglass/record/check 状态机不变）；chat 插件 ChatPane composer **直接 import** 引用（`ctx.input` 共享输入机制不建——单一机制优于特判，Stage A 同 bundle 直接 import 即可）。
- **前端降级（v0.29）**：voice 后端插件缺席时（订阅 retained mailbox `plugins:_:list`——非 RPC——清单无 `voice` 即缺席），VoiceInputButton 置灰禁用、tooltip 说明原因；chat 不硬依赖 voice，其余功能不受影响。插件上线/下线经 mailbox 更新自动反映。
- **外部依赖**：voice-service（默认 `ws://127.0.0.1:8765/v1/voice/ws`，Docker，faster-whisper + 可选 LLM refine）维持外部服务。

### A.9 display 层（layout/shell）

- `Workspace.vue`、`SplitNode.vue`、`stores/layout.ts` → **layout 插件**（Phase 1 先作为壳内建，Phase 5 完成插件化、可替换）。
- `ViewerPane.vue` → 通用 `PluginPaneHost`（§8.3）；15 行 v-else-if viewer 选择链消亡，改查 registry。
- `stores/paneToolbar.ts` → F2 registry 直接沿用其模式。
- `ConfigPanel.vue` → 设置壳（shell）+ per-plugin config section 贡献点。

### A.10 viewer.bus-inspector（Phase 2，调试工具，新增）

> 微内核下的刚需调试工具（§15 风险对策第 1 条"broker ring dump 查询"的产品化）。无现状代码对应。

- 后端：**开放订阅 `>`**（§5.3，无特权）捕获总线全部帧（event / mailbox set / RPC request+response / error），客户端过滤自身 origin 防回声；插件内维护 **ring buffer 默认 5000 条**（instance state 可调）。
- slots：`set-filter`（channel glob / 帧类型 / origin / trace_id / payload 文本）、`pause`、`resume`、`clear`；emits：`bus-inspector:{id}:matches`（命中帧流）、`bus-inspector:{id}:stats`（mailbox：速率、dropped 计数）。
- 前端 pane：filter bar + 实时表格（ts/type/channel/origin/trace/size，行展开 payload JSON）+ pause/resume/clear；**新消息追加不自动滚动**，提供"跳到最新"按钮。
- 防刷屏：瞬时流量超阈值时降采样并显示 dropped 计数；自身帧客户端过滤（§5.3）。
- 排期理由：Phase 3 起每个插件的联调都靠它看消息，故与 terminal 同批落地。

### A.11 完整性校验

- 后端 29 模块：上表覆盖 28；`__init__.py` 不计。
- 53 条路由：全部归入 K（3）/ C1（4）/ C3（0，库化）/ C4（静态+WS）/ files（12）/ git（6）/ terminal（6）/ chat（~22）/ voice（1）。
- 前端 10 viewer / 6 sidebar panel / 9 store / 2 api / 4 util：全部归档（inputSessions 归 chat、scrollMemory 归 files、paths/storage 归共享与 F6）。

---

*评审约定：每节讨论定稿后直接修订本文件并更新版本；§16 问题敲定一条勾一条。*
