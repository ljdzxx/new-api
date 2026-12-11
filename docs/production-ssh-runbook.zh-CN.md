# 生产环境 SSH 与排查手册

归档日期：2026-11-15（Asia/Shanghai）。依据：2026-11-14–15 本项目排查会话、用户执行的诊断安装记录、当前本机 ray.sh 与 deploy/README.md。本次仅归档，未重新连接生产刷新状态。

## 下次收到“去生产排查一下”时

1. 先读本手册，直接使用已授权的 ray 只读 SSH 入口；不重复询问这里已有的主机、用户名、密钥路径或诊断权限。
2. 先执行 diag status、diag nginx；需要时间关联时执行 diag host，确认四个实例状态和当前路由。
3. 用户指定 master/slave 时遵从指定；没有指定时，按当前 Nginx 路由定位承接请求的实例。上次排查目标为 new-api master / 13000，不把历史指向当作当前状态。
4. 对目标执行 inspect、status probe、最近一小时 logs，必要时与另一节点对照。历史故障优先使用已授权的 `docker logs --since ... --until ... CONTAINER`，不受 diag 的最近 2,000 行限制。健康状态不等于模型推理成功。
5. 用问题相关 request ID、时间窗、channel_id 筛选证据。需要 API 复测时使用当前可用的授权凭据，先发小规模请求，立即关联目标实例日志。
6. 报告实际项目、节点、端口、渠道和请求结果；区分 SSH 连通、HTTP 成功、响应 completed 与子代理任务成功。

默认沿用已授权的只读诊断，不部署、不重启、不改渠道/Nginx。新增权限应说明准确缺项。**当前偏好是 SSE；用户已明确停止 WebSocket 测试，除非以后明确恢复，否则不发 WS 探针。**

## SSH 入口

| 项目 | 已知配置 |
| --- | --- |
| 生产主机 / SSH 端口 | 167.160.90.42:22 |
| SSH 用户 | ray |
| 本机私钥路径 | ~/.ssh/ray_readonly_key |
| 本次 Windows 私钥位置 | C:\Users\ray\.ssh\ray_readonly_key |
| 本地项目目录 | C:\vs_project\new-api |
| 本地终端 | PowerShell |
| 连接方式 | 强制命令门禁，支持授权诊断、docker logs 及只读 SFTP，不是交互式 Linux shell |

PowerShell 最小检查（整行执行）：

~~~powershell
ssh -T -i "$HOME/.ssh/ray_readonly_key" -p 22 -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 ray@167.160.90.42 "diag status"
~~~

保留主机密钥校验。换机器缺少可信 known_hosts 记录，或指纹改变时，先核对可信指纹，不使用 StrictHostKeyChecking=no 绕过。不读取、打印或复制私钥内容。

同一轮可在本地 PowerShell 使用以下辅助函数：

~~~powershell
$prodSshArgs = @(
  '-T', '-i', "$HOME/.ssh/ray_readonly_key", '-p', '22',
  '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes',
  '-o', 'StrictHostKeyChecking=yes', '-o', 'ConnectTimeout=15'
)
function Invoke-ProductionDiag {
  param([Parameter(Mandatory=$true)][string]$DiagnosticCommand)
  & ssh @prodSshArgs 'ray@167.160.90.42' $DiagnosticCommand
  if ($LASTEXITCODE -ne 0) {
    throw "Production diagnostic failed: $DiagnosticCommand (exit $LASTEXITCODE)"
  }
}

Invoke-ProductionDiag 'diag status'
Invoke-ProductionDiag 'diag nginx'
Invoke-ProductionDiag 'diag inspect new-api master'
Invoke-ProductionDiag 'diag probe new-api master status'
Invoke-ProductionDiag 'diag logs new-api master 1'
~~~

每次只传一个白名单命令，不传 cd/cat/grep、管道、分号或 sudo 命令串；Docker 目前仅放行 `docker logs ...`。筛选在本机进行。门禁不提供任意 shell、SSH 端口转发、Docker 组或广泛 sudo。2026-11-17 已复核旧门禁还保留显式 `/usr/lib/openssh/sftp-server` 的只读 SFTP 分支，使用方式与读取边界见下文；不能将其等同于任意 SSH 文件读取或写入权限。

## 两项目、四实例与部署路径

| 项目 / 角色 | 容器名 | 镜像标签（历史配置） | 宿主机端口 → 容器端口 | 部署目录 |
| --- | --- | --- | --- | --- |
| new-api master | new-api-master | new-api-local:master | 13000 → 13000 | /opt/new-api |
| new-api slave | new-api-slave | new-api-local:slave | 13001 → 13001 | /opt/new-api |
| sub2api master | sub2api-ray-master-master-1 | sub2api-ray:master | 8080 → 8080 | /opt/sub2api/deploy-ray |
| sub2api slave | sub2api-ray-slave-slave-1 | sub2api-ray:slave | 8081 → 8080 | /opt/sub2api/deploy-ray |

这些是已确认部署映射，不保证未来状态不变。inspect 的 port_bindings 可能保留停止容器的配置，ports 才反映当时发布情况；不要仅凭配置端口断言服务运行。

### new-api

- 源码/部署根目录：/opt/new-api；部署脚本：/opt/new-api/deploy/deploy.sh。用法见 [Docker 部署文档](../deploy/README.md)，start/stop/update 不属于 ray 的诊断权限，不因“去排查”而执行。
- 默认共用 /opt/new-api/.env，只读挂载到容器 /app/.env。这里只记录路径，不读取或归档内容。
- master：/opt/new-api/deploy/data/master → /data；slave：/opt/new-api/deploy/data/slave → /data；各自 logs 子目录存日志。
- 部署脚本固定 PORT=13000/13001、NODE_TYPE=master/slave、TZ=Asia/Shanghai，构建 noweb 后端镜像。
- 更新一个节点不自动更新另一个。分别检查 image_id、image_created、started、health、restarts；同名镜像标签不能证明正在运行最新代码。
- 生产镜像曾没有 revision 标签，状态接口版本为空。不能用本地 HEAD 或镜像标签推断生产精确 commit。
- 部署文档要求主从共用外部数据库、Redis 和一致会话密钥；两个目录中的独立 SQLite 不自动同步。未读取生产 DSN，也未确认当前数据库引擎或连接值。

### sub2api

- 项目根目录 /opt/sub2api；Compose 工作目录 /opt/sub2api/deploy-ray；配置 /opt/sub2api/deploy-ray/compose.app.yml。
- Compose project：sub2api-ray-master、sub2api-ray-slave；service：master、slave。
- 数据卷 sub2api-ray-master_master_data、sub2api-ray-slave_slave_data，均挂载至对应容器 /app/data。
- 历史卷源路径：/var/lib/docker/volumes/sub2api-ray-master_master_data/_data、/var/lib/docker/volumes/sub2api-ray-slave_slave_data/_data。
- 2026-11-14 安装诊断权限时，sub2api master 为 running/healthy，slave 曾为 exited/unhealthy。仅为历史快照，下次必须刷新。

## 公网入口与路由

- 用户测试入口 https://api.jucodex.com，历史路径经过 Cloudflare Worker 再进入源站 Nginx。
- 本项目源站虚拟主机 alb.jucodex.com；历史配置文件 /etc/nginx/conf.d/alb.jucodex.com.conf；upstream 名 newapi_backend。
- 会话早期指向 127.0.0.1:13001（slave），后来改为 127.0.0.1:13000（master）。2026-11-15 00:25–00:28 的请求在 master 日志匹配。下次以 diag nginx 和请求日志重新确认。
- master.jucodex.com 是另一个 sub2api 入口，不是 new-api master；不可仅凭域名判断项目或角色。
- 同一 KEY 曾在渠道 312、345 间切换，最后一次 SSE 测试为 312。下次从 responses relay selected channel 日志确认，不当作永久路由。
- 尚未证明渠道 345 必然对应上述 sub2api 实例。未找到关联日志，不能单独证明该上游没有收到请求。
- 如需绕过 Worker 的 HTTPS 对照，保留 Host、TLS SNI 和证书校验。历史源站对照为 167.160.90.42:443 + alb.jucodex.com，不使用关闭证书验证的裸 IP 请求替代。

## 可用的只读诊断命令

PROJECT 仅接受 new-api / sub2api，ROLE 仅接受 master / slave。

| 命令 | 用途 / 限制 |
| --- | --- |
| diag help | 查看门禁支持的操作 |
| diag status | 汇总四容器状态、端口、挂载及部分标签 |
| diag host | UTC 时间、uptime、有限进程摘要 |
| diag nginx | 筛选后的 nginx -T 路由、代理及日志配置，不是任意配置文件读取 |
| diag inspect PROJECT ROLE | 指定容器与镜像状态、ID、时间、端口、挂载和允许的版本标签；不输出完整环境变量 |
| diag top PROJECT ROLE | 指定容器有限进程摘要 |
| diag logs PROJECT ROLE [HOURS] | HOURS=1–24，默认 1；最多最近 2,000 行，另有约 2 MB 输出上限和脱敏 |
| docker logs --timestamps --since START --until END CONTAINER | 2026-11-17 用户已开通并实测；直接按时间窗读取容器 stdout/stderr，无 diag 的 2,000 行限制；原始输出必须本机筛选脱敏 |
| diag probe PROJECT ROLE status | 主机回环 GET：new-api 为 /api/status，sub2api 为 /health |

~~~text
diag inspect new-api master
diag inspect new-api slave
diag inspect sub2api master
diag inspect sub2api slave
diag logs new-api master 1
diag logs new-api slave 1
diag logs sub2api master 1
diag logs sub2api slave 1
diag probe new-api master status
diag probe new-api slave status
~~~

门禁还支持 diag probe PROJECT ROLE websocket：token 仅从 stdin 读，只发 GET 握手，不发 response.create。**这里只归档其存在，不纳入当前默认流程；用户已停止 WS 测试。** 101 仅证明接入握手，不证明上游推理或子代理功能。

logs 最后一个数字是小时，不是行数；24 小时仍受最近 2,000 行限制。高流量时及时采集本次 ID，未命中需考虑截断、实例、时间及路由变化。只落盘和展示相关请求，并再次脱敏。

用户于 2026-11-17 明确授权直接执行 `docker logs`，并已在生产 root 终端完成配置：现有 SSH 门禁分派 `docker logs ...` 到 `sudo -n /usr/bin/docker logs ...`，sudoers 文件为 `/etc/sudoers.d/ray-docker-logs`，门禁备份为 `/usr/local/bin/sub2api-diag-entry.before-docker-logs-20261117-073316`。15:34（Asia/Shanghai）已实测能读取 new-api master 的历史错误日志，不需再次索要该权限。不因此执行其他 Docker 命令，也不延伸为部署、重启、补单或写数据库权限。

~~~powershell
Invoke-ProductionDiag 'docker logs --timestamps --since 2026-11-17T14:56:40+08:00 --until 2026-11-17T15:00:20+08:00 new-api-master'
~~~

调用日志命令时在本机捕获 stdout 和 stderr，先按订单号、请求 ID 或错误类型筛选，再对 `sign`、`key`、令牌和其他敏感字段脱敏后展示；不直接打印或落盘整个时间窗的生产原始日志。先取短时间窗，避免无边界读取或 `--follow` 长期占用连接。

Docker 外层日志时间曾为 UTC（Z），内层应用为 Asia/Shanghai。跨午夜时 request ID 日期与本地日期可能不同，用完整 ID 与带时区时间关联。

### new-api 历史日志的只读 SFTP 入口（2026-11-17 复核）

- Windows OpenSSH 使用 `sftp -s /usr/lib/openssh/sftp-server -b -`，沿用相同密钥、主机校验和连接参数。该分支在服务端以 `-R` 只读运行，文件权限仍有效；不上传、不修改权限。
- 已验证可以读取 `/opt/new-api/deploy/data/master/logs/oneapi-20261117.log`、`/var/log/nginx/alb.jucodex.com/access.log` 及 `/opt/new-api/` 下必要源码。日志达数百 MB，应按时间戳定位字节区间，在本机内存中筛选目标请求；不能整份下载或保存带签名的原始回调 URL。
- `controller/topup.go` 的易支付校验、入账错误当前使用标准库 `log.Printf`，写入容器 stderr；`logger.SetupLogger` 仅将 Gin writer 和项目 logger 写入每日文件。因此每日文件有回调访问记录，不等于有对应错误正文。
- 直接读取 new-api master 的 Docker JSON 日志文件曾被权限拒绝，不能绕过；2026-11-17 后续已由用户开通 `docker logs` 白名单，可通过时间窗读取同一容器的 stdout/stderr，无需再读原始 JSON 文件或让用户代查。

## 诊断门禁与权限维护

2026-11-14 用户以 root 执行 ray.sh 后，四服务诊断安装成功：

| 路径 | 作用 |
| --- | --- |
| C:\Users\ray\Downloads\tmp-ssh\ray.sh | 本机安装脚本原件，使用前确认仍存在 |
| /usr/local/bin/sub2api-diag-entry | 当时既有 SSH 强制命令门禁；名称含 sub2api，但已支持 new-api 诊断 |
| /usr/local/libexec/ray-services-diag/diag.py | 固定参数只读 helper |
| /etc/sudoers.d/ray-services-diag | 仅允许指定 helper 的 sudo 规则 |
| /usr/local/bin/sub2api-diag-entry.before-services-diag | 原门禁备份，保留旧白名单命令 |
| /var/backups/ray-services-diag.3Pf6aCIk | 用户当次安装输出的备份目录，仅作历史记录 |
| C:\Users\ray\Downloads\tmp-ssh\new-api-responses-ws.location.conf | 历史 Nginx 修复片段，不代表当前配置，不自动应用 |

管理员当时先执行 sudo bash ray.sh --check 只读预检，再执行 sudo bash ray.sh 安装。输出确认保留认证、转发限制和旧命令，不需要 SSH reload。ray 的受限连接不能执行此安装脚本。下次默认复用已有权限，不重新安装，不索要 root、不加 Docker 组。

若需要白名单外读取，先完成现有权限能做的定位，再说明准确缺项与原因；如确需扩展，由用户审核后以管理员身份执行范围有限的脚本。不假设 .env、数据库、容器 exec、重启或渠道修改已获授权。

## SSE / 子代理复测经验与证据

- 最近测试模型 gpt-6.1-sol。实际 KEY 不写入文件；新会话不能依赖旧运行时缓存，没有 KEY 也可先做 SSH 只读检查。
- SSE：POST /v1/responses、stream:true，小规模请求与短输出；拿到 x-oneapi-request-id 后立即对应到目标实例，核对渠道、终止事件、错误与结算。
- 渠道 345（2026-11-14）与 312（2026-11-15）均通过真实 Codex SSE 创建、结果回传和同一子代理追加任务。详情见 [审计报告](codex-subagent-audit.zh-CN.md)，历史通过不代替本次复测。
- 使用 codex-cli 0.167.0、隔离 CODEX_HOME/工作目录、read-only sandbox、一个子代理、provider supports_websockets=false；下次先确认本机版本。
- 回环记录转发器只允许 POST/SSE，阻止 GET/Upgrade并保留原 JSON；它是临时测试代码，不是生产组件，使用前审阅。
- --ephemeral 曾在创建继承历史的子代理时触发本地 no rollout found；隔离持久会话目录重试成功。保留失败证据，不把本地会话故障归给服务端。
- 渠道 312 返回过加密 spawn/followup message，需核对 encrypted_content、子请求及父代理实际收回的结果，不要求一定是明文。Codex 重放可能省略 response metadata，单独验证协议内容、call_id 和历史。
- production_probe 自定义工具脚本只能验证模拟编排；真实验收必须观察 Codex 原生协作工具执行、子请求和结果回传，不能只看最终成功标记。
- 应用结算日志不等同数据库余额对账，不把它称作完整账务审计。

历史本机结果目录（临时文件可能被清理，不作为永久依赖）：

~~~text
C:\Users\ray\AppData\Local\Temp\new-api-production-responses-probe\sse-channel345-20261114-235014
C:\Users\ray\AppData\Local\Temp\new-api-production-responses-probe\sse-channel312-20261115-002517
~~~

312 目录下 real-codex 保留首次临时会话失败；persistent-codex/real-codex 保留成功重试。关键时间与请求 ID 已归档在审计报告。

## 2026-11-17：渠道 324 的 HTTP Responses 400

- 故障证据来自用户提供的 2026-11-17 11:02:14（Asia/Shanghai）日志，请求 ID 为 `20261117030214289549247TJzx63vD`；路径为 `POST /v1/responses`，模型 `gpt-6.1-sol`，渠道 324，`channel_type=1`、`api_type=0`、`channel_pass_through=true`。返回 400：`function_call_output requires call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2`。
- 本次实时只读检查：Nginx 的 `alb.jucodex.com` / `newapi_backend`（包括 `/v1/responses`）仍指向 `127.0.0.1:13000`；new-api master、slave 均 running/healthy、restarts=0；master 状态探针 HTTP 200。这是排查时状态，不单独证明故障时请求所在节点或模型请求成功。
- 本机 sub2api 仓库的 `backend/internal/handler/openai_gateway_handler.go` / `validateFunctionCallOutputRequest` 含有完全相同的错误文本。该实现进入这一错误分支的条件是：存在 `function_call_output`，校验发现至少一个工具输出缺失或空 `call_id`，同时没有非空 `previous_response_id` 或可识别的工具调用上下文。末尾提及 WebSocket 是该分支的通用提示，不证明请求曾使用 WebSocket，也不证明必须改用 WebSocket。未读取渠道 324 的上游地址或核实其部署版本，不能据此认定它对应本机某个 sub2api 实例。
- 当前 new-api 工作树的该透传分支使用原始请求体，禁用字段过滤及 item ID 清理不删除工具输出的 `call_id`；三个本地专项回归 `TestResponsesSanitizersPreserveOpaqueToolAndAgentData`、`TestRemoveDisabledFieldsPreservesRawNumbersAndOrder`、`TestPassthroughHeaderOverridesKeepRawBody` 通过。这不替代生产请求体取证或镜像版本核验。
- `calculated_quota=2807` 是估算；同一日志的 `pre_consume_path=minimum_balance`、`effective_preconsume_quota=0` 表示最低余额门槛策略下实际预扣为零，不是本次 400 的原因，也不是实际结算凭据。未做数据库余额对账。
- 取证限制：诊断门禁的最近 2,000 行上限使 master 的 `logs ... 24` 仅覆盖排查时最近几分钟，未命中原始请求 ID；相关 sub2api 只读错误/系统日志时间窗查询也未命中，不能用未命中排除其他上游。尚无故障请求体，不能区分真实工具结果漏关联 ID，与 Desktop 页面快照、自动化/委派启动上下文被包装成无调用 ID 的工具输出等兼容情形。
- 后续仍以 HTTP/SSE 为准：真实工具结果应携带原始 `call_id` 和可重放的对应调用历史；无真实调用的客户端注入上下文应由明确识别其协议的兼容层规范化，不能随意补造 `call_id`。进一步取证只需脱敏的 item `type/name/namespace/call_id`、调用对应关系及 `previous_response_id` 是否存在，不索要 API Key 或工具输出正文。本次未部署、重启、修改生产配置或发起模型/WS 探针。

## 2026-11-17：new-api 易支付异步通知返回 fail

- 用户提供收单号 `20261117145618502361`，三次通知显示 HTTP 200、正文 `fail`。实时 Nginx `alb.jucodex.com` / `newapi_backend` 指向 `127.0.0.1:13000`；new-api master 容器 `f317c212fda6` 健康运行，启动于当日 14:41:26（Asia/Shanghai），重启次数为 0，状态探针 HTTP 200。这里不把聚合状态输出中的其他项目当作本次排查目标。
- 只读读取 new-api master 每日日志，在 14:56:57、14:59:59、15:00:00 匹配到三次 `GET /api/user/epay/notify`，收单号均为上述号码，本站商户单号为 `USR1NOYifzaH1794898578`，支付方式 `wxpay`、通知金额 `5`、支付状态 `TRADE_SUCCESS`。访问日志仅证明请求到达；没有查询生产数据库或证明余额是否入账。签名不归档。
- 生产工作目录 `service/payment_epay_query.go`、`controller/epay_guard.go`、`controller/topup.go` 与本机提交 `11a3044aa4` 对应文件逐字节相同；没有容器构建提交标签，这不单独证明运行二进制与源码一致。
- 已复现协议问题：`QueryEpayOrder` 将渠道地址拼接为 `.../api/pay/query`，以 POST 和 MD5 签名查单；对现有渠道候选地址 `https://pay.88yyw.cn/xpay/epay/api/pay/query` 做不含密钥的只读探测，HTTP 200、响应为 `{"code":404,"message":"Not Found","data":{},"redirect":""}`。`/xpay/epay/api.php?act=order` 最初依据常见易支付协议及本机另一项目既有适配代码提出，并非来自该商户平台的官方文档；未填商户 ID 返回“请输入商户ID”，只填通知中的商户 ID 返回“请输入商户通讯密钥”。这些响应仅证明该 PHP 兼容候选入口会处理商户认证校验，不能证明 `act=order` 已被认证调用并返回正确订单。未读取或使用商户密钥，没有完成该笔订单的认证查单，不能将该候选写成已确认的正确查单接口，也不能断言成功响应结构及成功码。
- 15:34 复核：用户开通 `docker logs` 后，直接读取 `new-api-master` 的 14:56:40–15:00:20 +08:00 时间窗，共返回 3,989 行，在本机仅筛选出本单三条访问日志及三条错误日志。14:56:57、14:59:59、15:00:00 三条错误完全一致：`易支付回调校验失败 order=USR1NOYifzaH1794898578 err=epay order query failed: code=404 msg=`。至此已逐条确认，不再只是候选原因。
- 故障链路为：通知到达 new-api → 订单/渠道、本地签名、支付方式及通知金额检查通过 → 主动远程查单返回业务码 404 → 拒绝该回调并回复 HTTP 200、正文 `fail`。这三次均未进入 `CompleteEpayTopup` 入账步骤；不是三次通知没有送达，也不是这三次本地验签或充值限额拒绝。`msg` 为空是因为解析器只读 `msg`，而该网关错误字段名为 `message`。
- 排查结论：new-api 查单协议/路径适配错误，导致这三次真实付款通知均被主动查单校验拒绝。尚未查询订单数据库或认证查单，因此不把“三次回调未入账”等同于“该订单从未通过其他方式入账”，也不据此直接补发余额。修复协议并核对订单状态后，才能使用幂等处理安全重试。
- 本次仅状态、路由、目标历史访问日志、相关源码及无认证网关路由探测；未部署、重启、改渠道、改余额、补单或重放支付通知。修复应适配实际易支付查单协议和返回结构，保留签名、商户、订单、方式和实付金额核验，不能直接跳过远程验证或将 `fail` 改为 `success`。
- 后续用户提供该平台官方查单文档，明确 `GET /xpay/epay/api.php?act=order&pid=...&key=...`，支持 `trade_no` 或 `out_trade_no`，查询成功码为 `1`、支付成功状态为 `1`。据此在本地实现按渠道选择原 POST 签名协议或 PHP GET 密钥协议，配置说明见 [易支付多渠道配置与切换](epay-multi-channel.zh-CN.md#查单接口选择)。这属于用户提供的协议依据，不是生产认证查单验证；尚未部署修复或恢复本单。接口随订单渠道版本冻结，修改当前渠道不会自动更改本单历史版本。

## 2026-11-18：同一用户两笔易支付订单的通知核查

- 当日 `diag nginx` 指向 new-api master / 13000。按用户提供的两个本站单号筛选该实例 10:16:30–10:47:30（北京时间）的容器日志，再以同一单号和时间关联源站 Nginx 访问日志。
- 充值单与订阅单的单号生成时间相隔 16 秒，充值在先。订阅单 10:18:28 首次收到支付宝方式、279.30 元、`TRADE_SUCCESS` 通知，10:21:30–10:21:44 又收到五次相同流水的通知。充值单 10:19:32 收到支付宝方式、500.00 元、`TRADE_SUCCESS` 通知。两单易支付平台流水不同。
- 七次请求均为 HTTP 200。订阅单六条 Nginx 记录的响应长度都是 28 字节，充值单一条为 31 字节。本地 API 路由启用 gzip，以 Go 默认 gzip 验算，`fail` 对应 28 字节、`success` 对应 31 字节。长度与订阅通知被拒、充值通知被接受吻合。日志未包含响应正文、原始支付宝实收明细或本站余额流水。
- 商户补充其支付宝账单仅支付 279.31 元（有优惠），并确认 500 元充值成功入账，随后手工退款。订阅成功通知写的是 279.30 元，两种记录相差 0.01 元，原因待凭收单明细核实。
- 在 10:19:32–15:09:06 的源站访问记录中，14:42:28 有一笔后台充值退款请求，HTTP 200。日志未记录 POST 请求体或目标单号。现有只读诊断门禁没有账务查询命令，仍缺目标单的数据库终态、额度变动明细和收款方原始交易号。现有记录无法独立还原易支付平台把大单标为成功的操作。
- 本地 `MarkTopUpRefunded` 的余额订单分支要求订单此前为成功状态，记录退款并重算累计充值和等级。可用额度需另查余额变动记录，单独执行标记退款不会扣回该笔额度。


## 2026-11-18：微信充值通知金额与主动查单金额不同

- 北京时间 20:52:10，生产 new-api master（13000）收到充值单 `USR1NOTTQS5O1795006279` 的 `wxpay` 成功通知。目标订单日志记录 `epay query money mismatch: query=1.08 callback=1 order=1.000000`。
- 本地 `controller/epay_guard.go` 要求主动查单和通知算出的差额一致。该笔分别为 0.08 元和 0 元，处理函数在调用充值入账前返回 `fail`。诊断依据为生产容器日志和本地代码，账务终态未通过数据库核验。

## 2026-11-22：渠道 350 的 HTTP Responses 工具结果校验失败

- 北京时间 20:18:19，`new-api-master`（13000）记录请求 `20261122121818759308343YN9lEdeM`，`POST /v1/responses` 经渠道 350 转发 `gpt-6.2-sol`，渠道开启请求体透传，约 285 ms 后返回 HTTP 400，错误为 `function_call_output requires call_id on HTTP requests`。排查时 Nginx 的 `/v1/responses` 指向该实例，状态探针返回 200。
- 在 master 的 20:17:18–20:19:20 日志中，按请求 ID 关联同一窗口内选中渠道 350、该模型的记录和最终访问记录，找到 5 个 HTTP 200、4 个 HTTP 400。渠道 350 的相同校验错误涉及 4 个不同请求 ID。
- new-api 将这条错误记录在渠道 350 名下，报错指向工具结果的 `call_id`。定位具体输入项及字段在哪一层缺失，需要比对该请求入站与转发时的脱敏字段。
- 本次请求按最低余额策略计算额度 10163，钱包实际预扣为 0。日志仅反映预扣阶段。

- 扩展到 20:10–20:55 的 master 日志，按请求 ID 去重，共 8 笔相同报错，均属于同一用户、同一令牌、渠道 350。首末时间分别为 20:18:19 和 20:35:12。7 笔使用 `gpt-6.2-sol`，1 笔使用 `gpt-6.1-sol`。同窗口中选中渠道 350 和 `gpt-6.2-sol` 的请求有 127 笔最终 HTTP 200。8 笔均无 item ID 清理或 reasoning 恢复日志。示例请求同秒、同路径、同状态的源站访问记录只有一条，User-Agent 含 Codex 标识。
- 本地以 HTTP 模拟上游捕获渠道透传的实际请求体。并行调用的结果倒序返回时，原有 `call_id` 保持对应，包括触发非法 item `id` 清理的情况。客户端省略 `call_id` 或仅传空格时，原值也会到达上游。原生 SSE 的工具调用 added、done 和 completed 三个事件保留了上游提供的 `call_id`。生产既有日志缺少工具项结构，无法回溯这 8 笔的入站字段。

- 另查北京时间 18:42–18:53，渠道 350 对用户 ID 374 的 7 个独立请求返回相同 `function_call_output requires call_id` 错误，首末为 18:43:53 和 18:51:06，涉及 5 个模型。结合 20:10–20:55 窗口，两个用户 ID（374、140）共出现 15 笔同文 400，对当日影响范围只取下限。
- 11:23–11:27 窗口内，11:25:04 的请求 `20261122032503947935152Lv0wkQ7u`（用户 ID 4090、渠道 350、`gpt-6.2-astra`）返回 HTTP 400，错误原文指出该模型不支持值 `none`，列出的支持值为 `low`、`medium`、`high`、`xhigh` 和 `max`。该窗口命中 `function_call_output requires call_id` 的请求数为 0。

### 2026-11-22 晚：根因定位与 new-api 侧兜底（已上线并验证）

- 上游判定条件（依据本机 sub2api 源码 `backend/internal/handler/openai_gateway_handler.go` 的 `validateFunctionCallOutputRequest` 与 `backend/internal/service/openai_tool_continuation.go` 的 `ValidateFunctionCallOutputContextBytes`）按顺序放行：`previous_response_id` 非空即放行；存在任意带非空 `call_id` 的调用项（`function_call` / `custom_tool_call` / `local_shell_call` / `tool_search_call` / `mcp_tool_call`）即放行；否则只要有结果项缺 `call_id` 或为空白，就返回这条 400。错误末尾的 WebSocket 措辞是该分支的通用提示，不表示请求使用过 WebSocket，也不表示必须改用 WebSocket。
- 22:06:54 的失败请求 `20261122140653817328413z3KxZS03`（用户 140、令牌「土耳其」、渠道 350、`gpt-6.2-sol`）由本次新增诊断日志记录为 `inbound={Calls:0 Outputs:2 MissingCallID:2 FirstMissingIndex:40 PreviousResponse:false}`，出站与入站完全一致。据此确认 new-api 未改动或丢失 `call_id`，该请求属于「输入中没有任何调用项的悬空工具结果」，在严格上游上必然 400。
- 修复分两次提交。`7496bfd34e` 增加 Codex 外部上下文白名单改写，覆盖 `browser_info`、`goal_objective`、`untrusted_context`、`codex_apps_open_page`、`codex_apps_selected_page_part_N_of_M`，并要求 `namespace=agent` 与合法 output 形状。`06c4b9c779` 增加悬空工具结果兜底，仅在「`previous_response_id` 为空」且「输入内无带 `call_id` 的调用项」且「存在缺 `call_id` 的结果项」时触发，精确复刻上游的接受规则。两处都只改写命中的项为普通 user message，不补造 `call_id`，真实工具调用与其结果保持原样；改写作用于出站副本，不影响客户端保存的历史。
- 生效日志为 `[responses codex context normalize] normalized=N names=[...] passthrough=...`。白名单命中记录真实项名，被兜底接住的项以 `?` 前缀标记。另在 `responses tool output rejected` 中增加 `MissingNames`，最多记录 5 个缺 `call_id` 的项名（无 name 时取 namespace），不记录 output 正文。
- 部署与验证：slave（13001）于北京时间 21:59 更新，只含第一版；master（13000）于 22:34 更新，含两版。两节点均 running/healthy、restarts=0，每次切换后以 `diag nginx` 复核 `newapi_backend` 指向。
- slave 22:00–22:10 窗口：白名单命中 5 次，另有 1 笔 400，即上面的 `Calls:0` 请求。这说明第一版覆盖不足，据此补了第二版。
- master 22:41:35 以探针 `20261122144135594628489NznLTnYS` 验证兜底：请求体含两个无 `call_id` 的 `function_call_output` 且无 `previous_response_id`，走渠道 350，日志记录 `normalized=2 names=[?probe_dangling ?probe_dangling] passthrough=true`，最终 HTTP 200 且上游返回 `NORMALIZER_OK`。同一形状在 22:06 的 slave 上为 400，构成前后对照。
- master 22:34:30–22:44:12 全窗口：归一化命中 6 次（5 次渠道 312 页面上下文自然流量 + 1 次上述探针），`function_call_output requires call_id` 400 为 0，`tool output rejected` 诊断日志为 0。
- 遗留：slave 仍为 21:59 镜像，不含第二版兜底，若流量切回 13001，悬空工具结果类请求会重新 400，两节点应保持一致。master 观察窗口仅约 10 分钟，兜底目前只有探针证据，尚未观察到真实用户以该形状复现；后续可按 `names=[?` 检索自然流量命中。

## 2026-11-26：固定服务档位 SSE 一致性复测

- UTC 13:45（北京时间 21:45）使用用户当次提供的凭据，向公网入口的 `/v1/responses` 和 `/v1/chat/completions` 各发送两个小规模 SSE 请求：`gpt-6.2-sol` 显式请求 `service_tier=ultrafast`，`gpt-5.6-sol` 显式请求 `service_tier=fast`。用户确认已开启固定服务档位计费；本次未读取或修改渠道配置。
- 当次 `diag nginx` 确认 `newapi_backend` 指向 slave / 13001。`diag status` 显示 slave 健康运行，启动时间为 `2026-11-26T12:35:30Z`；master 仍为 11 月 22 日启动的实例，不能将本次结果外推至 master。
- 四次请求均 HTTP 200。两个 Responses 流各有 11 个事件，其中 `response.created`、`response.in_progress`、`response.completed` 的 `response.service_tier` 均与请求一致，终态为 completed；两个 Chat Completions 流各有 4 个 JSON chunk（含 usage），所有 chunk 的顶层 `service_tier` 均一致，且收到 stop 和 `[DONE]`。无档位缺失、不一致或 JSON 解析失败。
- 对应请求 ID：Responses / gpt-6.2-sol 为 `202611261345198556998145CFYm797`，Responses / gpt-5.6-sol 为 `20261126134522539101625PtGxZeM2`；Chat / gpt-6.2-sol 为 `20261126134524955285735RUiLjrtY`，Chat / gpt-5.6-sol 为 `20261126134526612951984K0IYFBqJ`。slave 容器日志按这些 ID 关联，确认由渠道 360 处理。
- 验证边界：仅验证上述显式请求档位与下游 SSE 一致；未测试请求档位冲突或省略时的覆盖行为、非流式响应、Compact 或 WebSocket，未取证实际出站请求及上游原始档位，不据此证明上游实际调度档位。未启动本地前后端服务，未部署、重启或更改生产配置；凭据不落盘。

## 2026-11-27：渠道 198 的 Claude thinking 模式被上游拒绝

- 北京时间 16:37:07，请求 `20261127083706938995114my0Chhdb` 在 new-api slave / 13001 通过渠道 198 请求 `claude-sonnet-5-5`，路径为 `POST /v1/messages?beta=true`，最终 HTTP 400，耗时约 289 ms。上游错误原文为 `claude-sonnet-5-5 requires adaptive thinking or thinking.type=between_tools; omit thinking or use one of those modes`。
- 日志明确记录 `upstream_status=400`、`mapped_status=400`、`channel_type=14`、`api_type=1`、`pass_through_channel=true`、`mapped=false`、`param_override=0`、`retry=0`。客户端标识为 `claude-cli/2.1.332 (external, claude-vscode, agent-sdk/0.3.332)`。现有目标请求日志没有 thinking 字段值，不能断言具体是 enabled、disabled 或其他模式。
- 按 16:20:00–16:50:00 +08:00 的时间参数读取 slave 容器日志（采集启动时约 16:49，故末端只覆盖当时已经产生的日志），本机筛选 `channel error` 并按请求 ID 去重，发现 24 笔相同 thinking 错误，全部为渠道 198、上述模型，首末错误时间为 16:33:03 与 16:46:24。一次请求在多个层次记录错误，不能将原始错误行数当作请求数。
- 当次 `diag nginx` 确认 newapi_backend 指向 13001；slave healthy、restarts=0，状态探针 HTTP 200；master 为 exited，当前路由未指向它。本次错误有上游明确返回的模型参数校验证据。
- 本地 `relay/claude_handler.go` 的透传分支在未做模型映射时直接使用原始请求体，结构化请求上的 thinking 处理不会自动写回该透传体。这是本地代码证据，未核验生产运行二进制的精确提交，也没有采集该请求原始正文。
- 处理方向：按此上游返回的要求调整该模型请求的 thinking 模式，或省略 thinking；需用小规模请求验证上游实际接受情况。不能仅修改结构化 DTO 的 thinking 逻辑就认为透传请求已修复。本次仅只读排查，未发模型探针、部署、重启或修改渠道。

### 同次排查补充：失败后的相邻成功请求

- 目标请求在 16:37:07.228 返回最终 HTTP 400，`retry=0`。随后同一用户、同一令牌、同一模型和渠道 198 的独立请求 `20261127083707940339456zo9xAIp3` 在约 16:37:07.940 开始，16:37:18.576 返回 HTTP 200，耗时约 10.636 秒；不是目标请求在 new-api 内部重试后成功，也没有切换 new-api 渠道。
- 两笔预估日志的 `output_estimate_source` 均为 `max_tokens`，失败请求的输出上限估算为 64，后一笔为 64000；输入 token 估算分别为 42555 与 33755。这些是请求预估值，不是实际消耗，说明不能把后一笔当作参数完全相同的重放。此前同一用户/令牌/模型/渠道的两笔请求也分别在 16:37:01 和 16:37:06 返回 HTTP 200。
- 可能是辅助短输出请求失败后主请求继续，或客户端改变参数后另发请求；仅凭相邻时间、相同令牌和模型，不能证明业务上的重试关系。缺少两笔 thinking 字段及客户端调用用途，尚不能判断具体是哪一种；HTTP 200 也不单独证明流式响应正常完成。

## 2026-11-29 OpenAI 渠道响应模型名复测

- 北京时间 10:33，经 `api.jucodex.com` 对 `gpt-6-astra` 和 `gpt-6.1-sol` 分别测试 Chat Completions、Responses 的 JSON 和 SSE。8 个请求均返回 HTTP 200 和文本 `OK`，8 个请求 ID 均在 new-api slave 的渠道 260 日志中匹配。Nginx 当时指向 13001，Responses 选渠日志记录 `channel_type=1`。
- 两个别名的 JSON 响应均返回请求原名。每个 Chat SSE 的 4 个数据块（含用量块）均返回请求原名，并收到 `[DONE]`。每个 Responses SSE 的 3 个响应对象均返回请求原名，并收到 `response.completed`。两次 Responses SSE 的请求 ID 分别为 `20261129023342609726180SKmXKGzB` 和 `20261129023347677717022ZZsJkK5A`。
- 选渠日志生成于模型映射之前。此次客户端结果验证了响应模型名，实际发往上游的模型名仍需通过对应消费日志的管理员字段 `other.admin_info.upstream_model` 核实。

## 2026-12-01 渠道 362 的 Gemini Messages 请求返回 400

- 北京时间 12:38:43–12:38:52，三个指定请求均在 new-api slave（13001）命中，路径为 `POST /v1/messages?beta=true`，用户 ID 为 91。渠道 362 使用 Gemini 适配器，入站与上游模型名均为 `gemini-4-neon`。三笔均通过额度检查，日志均记录 `upstream_status=400`、`mapped_status=400`、`retry=0`，最终访问状态均为 400。
- 上游错误文本为 `The upstream service returned an error.`，附渠道侧请求 ID。按时间顺序，本地与上游 ID 的对应关系为：

| new-api Request ID | 渠道侧 Request ID | 请求耗时 |
|---|---|---:|
| `20261201043843318947744QqIQ9RIT` | `202612010438458093808338268d9d6fdcQmNzh` | 6.995 s |
| `20261201043850555575288AEyQ4AT6` | `202612010438509786718078268d9d6PGZnfvdc` | 0.662 s |
| `20261201043851812572876EJ2Hdwp3` | `202612010438521891215938268d9d6xSlGx29W` | 0.581 s |

- 渠道 362 指向 `localhost-sub2`，当前 Nginx 的 `sub2_backend` 指向 8081（sub2api slave）。按上游错误中的三个 ID 精确关联 sub2api 的 `ops_error_logs` 记录 12276505、12276506、12276507。三笔均进入 `/v1beta/models/gemini-4-neon:streamGenerateContent`，最终由上游账号 96 返回 HTTP 400、`INVALID_ARGUMENT`。首笔先由账号 98 返回 502（`Upstream access forbidden, please contact administrator`），sub2api 随后切到账号 96；另两笔各只有一次上游错误事件。
- 北京时间 12:37:30–12:40:00，在 new-api slave 同时匹配渠道 362、该模型的预估日志及最终访问日志，得到 18 笔 Messages 请求，其中 17 笔 HTTP 400、1 笔 HTTP 200。三笔目标请求均关闭原始请求体透传，现有错误记录没有给出具体失败字段。进一步定位应由账号 96 的供方按表中上游 ID 查询原始校验详情。

### 同日 12:51–12:54 公网 SSE 复测

- 使用当次提供的测试凭据请求 `POST /v1/messages?beta=true` 和 `gemini-4-neon`。13 个请求均返回 HTTP 200、文本 `OK`、`stop_reason=end_turn` 及 `message_stop`。覆盖最小文本、输出上限 32000、单工具声明及历史、enabled/adaptive thinking，以及并行工具结果顺序、倒序和一个结果 ID 不匹配的合成样例。最后一个样例验证了当次请求能完成，未检验上游对工具结果的语义理解。
- Claude Code 2.1.333 在隔离空目录中生成工具声明和请求选项。使用实际 beta 请求头，先测试 3 个工具，再测试含 22 个工具及 thinking、context_management、output_config 的请求。长上下文样例共 181887 字节，new-api 预估输入 36928 tokens，sub2api 对应消费记录输入为 40060 tokens。该样例 ID 为 `20261201045305335407118tPgqWXGD`，最小请求为 `20261201045139637605537fuYycIpF`。
- 探针使用合成内容；历史请求来自 Claude Code 2.1.332，日志中的 new-api 用户 ID 为 91，本次测试凭据对应用户 ID 为 1。new-api 探针日志按本地 Request ID 核对，sub2api 消费记录按模型、分组、完成时间及输出 token 数对照。现有测试未复现历史 400。

### 同日 12:58–13:04 原版 Claude Code 直连复现

- 在隔离目录使用实际 Claude Code 2.1.332 二进制直接访问公网端点，客户端自行构造请求、接收响应。默认配置下，简短文本请求 `2026120104590021993588IAUIak8M` 和读文件请求 `20261201045928952437333ZtRRV3gk` 均最终返回 400。再以官方 Agent SDK 0.3.332 启动同一二进制，指定 VS Code entrypoint，请求 `20261201050203936532016ruKsZFiq` 同样失败。生产日志中该请求的 User-Agent 与历史故障逐字相同，三笔都匹配 new-api 渠道 362 及 sub2api 上游账号 96。SDK 测试覆盖客户端调用链，未运行 VS Code 图形界面或恢复用户会话。
- 用回环采集隔离测试会话的客户端请求做字段对照。原请求复测为 400，保留其他字段，仅替换顶层 `system` 为简短中性提示后为 200 并收到 `message_stop`。去掉工具、替换用户消息或去掉 thinking 等选项，仍为 400。单独保留 `x-anthropic-billing-header` 文本块为 400，单独保留默认长系统说明也为 400；同长度的中性文本为 200。报错只给出通用消息，尚无供方内部校验规则。
- 用原版 CLI 做两项配置的交叉对照。仅设 `CLAUDE_CODE_ATTRIBUTION_HEADER=0` 仍为 400，仅通过 `--system-prompt` 替换默认说明也为 400。两项同时使用，CLI 成功执行 Glob、Read 并返回本地测试文件中的标记，三次 new-api 请求均为 200。官方 SDK 用相同环境变量与自定义 `systemPrompt` 也完成三轮工具对话，最终请求 `20261201050426107311520POuZkn5w`。这属于诊断对照，会替换客户端默认系统说明，未部署生产修复。

- 13:10 渠道参数覆盖验证：用本地 Gemini 适配器转换上次捕获的隔离 CLI 请求，经实际覆盖引擎执行 `set systemInstruction.parts.0.text`，内容为 `You are a helpful coding assistant. Use the requested tools and respond briefly.`。以 AND 同时匹配原模型 `gemini-4-neon`、路径前缀 `/v1/messages`、User-Agent 前缀 `claude-cli/`、该文本前缀 `x-anthropic-billing-header:`。六组命中与跳过测试通过。把生成的 Gemini 请求体通过公网原生流式接口发送，请求 `20261201051003703958173erDeiVKF` 返回 HTTP 200、预期文本和 `finishReason=STOP`。生产参数覆盖未修改；这条规则会整体替换命中请求的合并系统文本，包括其中附加的自定义指令。

## 2026-12-04 微信充值成功通知与主动查单状态不一致

- 北京时间 08:47:58 和 08:48:38，new-api slave（13001）两次收到收单号 `20261204084444557222`、本站商户单号 `USR6536NOhQilh41796345083` 的充值通知。两次均为 `wxpay`、金额 5 元、`TRADE_SUCCESS`，源站访问日志均记录 HTTP 200。
- 两次回调在同一商户单号下均记录 `epay order is not paid: status=0`。本站主动查单要求支付状态为 `1`，因此这两次均在充值入账前返回 `fail`。支付平台原始收款流水和本站订单最终账务状态未核验。

## 2026-12-04 微信充值支付已核实，本站余额更新失败

- 系统单号 `20261204102840494665`，商户单号 `USR1NOYB0Xq71796351320`。北京时间 10:29:44、10:30:37，源站与 new-api slave（13001）均记录该单的 1 元微信支付成功通知，两次 HTTP 状态均为 200。
- 两次应用日志都记录“易支付充值已核实支付通知，入账失败”，错误为“用户不存在或余额超过安全上限”。支付校验已通过，余额更新未命中用户行，事务回滚，回调返回 `fail`。
- 北京时间 10:47，管理员放通固定只读命令 `wallet-order-102840`。沿用本手册 SSH 入口执行该命令，查询仅关联此单与所属钱包。数据库显示用户存在且未软删除，钱包原有额度已经超过易支付入账上限 2,147,483,647，本单应增加 525,000 额度。订单当时仍为 `pending`，`complete_time=0`。结合两次入账错误，已定位为钱包余额上限。该查询未覆盖历史余额流水。
- 易支付创建充值单时检查用户存在、报价和渠道限制，余额加上本单额度是否超限留到支付核实后的入账事务才检查。这使余额已超限的用户仍可下单并完成外部付款。易支付后台补单走同一入账检查。

## 2026-12-04 渠道 368 的 DeepSeek Messages 请求返回 HTML

- 北京时间 15:20–16:50，new-api slave（13001）日志按请求 ID 去重，用户 470、令牌 7639 的 41 笔请求均进入渠道 368 的 `POST /v1/messages`，其中 `deepseek-flash` 26 笔、`deepseek-v4-pro` 15 笔。41 笔最终均为 HTTP 200，总 token 数均为 0。指定请求 `20261204084808843089694X0KTaStG` 通过钱包余额检查，耗时约 208 ms。同秒同路径唯一的源站访问记录为 HTTP 200、响应体 75,403 字节、User-Agent 为 `Go-http-client/2.0`。
- 16:55 使用单独的测试令牌 7643 经公网复测，四笔均命中渠道 368。Flash 分别测试 `max_tokens=64` 和 `100000`，Pro 测试 64，另测 Flash 的 `/v1/messages?beta=true`。四笔均为 HTTP 200、`Content-Type: text/event-stream`，实际正文均为 75,403 字节的 HTML，标题为 `AIHub - AI API Gateway`，没有 SSE 事件。Flash 首笔请求 ID 为 `20261204085527861852011cE1M1nbR`。
- 16:56 原版 Claude Code 2.1.336 在隔离配置下用同一测试令牌请求 `deepseek-flash`。两笔均命中渠道 368 和 `/v1/messages?beta=true`。第一笔为 200、总 token 数 0，第二笔 `20261204085644194982224VNMRYXmu` 返回 500，错误为 `invalid character '<' looking for beginning of value`，CLI 以错误退出。历史故障请求正文未采集，渠道实际出站 URL 和 AIHub 路由配置未核验。

- 17:01:13 的后台“模型测试”（管理请求 `20261204090112985709636I7O5SdyS`）明确指定 `model=deepseek-flash`、`endpoint_type=anthropic`、`stream=true`。渠道 368 的测试响应日志以 `<!doctype html>` 开头，按流式测试的 8 KiB 上限截取，截取部分没有 SSE 事件。当前测试逻辑检查 JSON 或 SSE 中的显式错误，HTML 可通过检查并写入“模型测试”消费日志。
- 同次测试日志记录渠道类型 43（DeepSeek）、Base URL 为 `https://aihub.dog`、模型未映射。生产工作目录的 DeepSeek 适配器在 Claude 格式下拼接 `/anthropic/v1/messages`。对 AIHub 直接发送两笔不带凭据、其余相同的 Messages POST，`/anthropic/v1/messages` 返回 HTTP 200、`text/html`、75,403 字节，页面标题为 `AIHub - AI API Gateway`；`/v1/messages` 返回 HTTP 401、JSON，明确要求 API Key。前者复现故障网页，后者进入 API 鉴权；后者携带有效上游凭据的推理结果尚未验证。

## 2026-12-09 渠道 329 拒绝 Responses WebSocket 请求

- 北京时间 11:54:01，请求 `f69cf73a8b64405c97ef3431ca1b1a62` 在 new-api master（13000）命中渠道 329，模型为 `gpt-6.1-sol`。网关处理 WebSocket 的 `response.create` 时返回 400，错误为 `Responses WebSocket requires an enabled native OpenAI/Codex channel`。排查时 Nginx 的 `newapi_backend` 指向 13000，master 状态探针返回 200。
- 11:53:00 至 11:55:00（不含结束时刻），master 的渠道 329 有 3 个独立请求 ID 触发相同错误。同窗口该渠道、同模型的 14 条 Responses 选渠日志均为 `channel_type=1`、`api_type=0`（原生 OpenAI）。结合 `relay/responses_handler.go` 的判断，可定位为此次请求使用的渠道设置中 `responses_websocket_enabled` 未生效。此检查发生在向上游发起请求前，并标记跳过重试。未读取数据库配置，无法区分未开启与已保存但运行实例尚未加载。
- 目标请求在选渠前后各计算一次额度，均为 57523。钱包信任路径记录 `effective_preconsume_quota=0`。本次依据已有生产日志定位，未发起 WebSocket 探针，未核对钱包流水或上游 WebSocket 能力。

## 2026-12-11 new-api slave 持续高 CPU

- 用户截图时间为宿主机 07:49:42 UTC（北京时间 15:49:42）。`diag top` 将 PID 2535815 对应到 slave / 13001，master / 13000 的 PID 为 3055967。`diag nginx` 显示 `newapi_backend` 指向 13001。两节点均 healthy，重启计数均为 0。
- 宿主机有 72 个逻辑 CPU。用只读 SFTP 读取宿主机与上述两进程的 CPU 计数器，三段约 8 秒的差分显示 slave 分别使用约 40.2、34.4、36.7 个核，其中系统态约 0.55–0.69 核。同期 master 使用约 0.03–0.04 核。另一次约 11.5 秒的线程采样合计约 36.2 核，CPU 时间分布在多个线程。slave 当时运行约 23.9 小时，启动以来平均约 21.5 核。
- UTC 07:49:00–07:50:00，slave 记录 64 笔完成的 `/v1/responses`，其中 60 笔 HTTP 200、2 笔 503、1 笔 502、1 笔 404。源站 Nginx 同分钟同路径的状态计数一致。master 同窗的 12 条 Gin 访问记录均为 `/api/status`。
- UTC 07:47:00–07:52:00，slave 完成 308 笔 `/v1/responses`，其中 285 笔 HTTP 200。另按请求 ID 对所有路径的 `raw_input_tokens` 预扣计算记录去重，321 笔合计约 3471 万，P50 为 90018，P95 为 249140，最大为 487855。预估和完成分别按各自的日志时间统计，两个集合不完全相同。上述数字衡量输入规模，不能换算为 CPU 时间。
- 上述 321 笔从本地请求 ID 的生成时间到窗口中首条输入预估记录，墙钟耗时中位数 0.62 秒、P95 2.53 秒、最长 6.35 秒，合计约 275 秒。它只覆盖已到达预估记录的请求与相应处理阶段。计时按请求 ID 中的 UTC 整秒及末尾随机串之前的十进制纳秒余数还原；纳秒字段无左侧补零。
- 截至本次只读采样，已定位到承接流量的 slave 进程在多线程上持续消耗用户态 CPU。长上下文处理是待验证的线索；尚缺该 PID 高占用期间的函数级 CPU 样本，无法分摊分词、JSON 处理、Go 运行时及其他工作的占比。
- 随后管理员对同一 PID 采集 15 秒 `perf record -e cpu-clock:u -F 49 -g`。报告约 2.6 万个样本，丢失 0；估算用户态 CPU 时间为 537.7 秒，平均约 35.8 核。`--no-children` 报告中两个热点的直接占比分别为 42.77% 和 11.11%，其调用栈从 `0x1700bcb` 到 `0x1cc1073` 的五帧一致。两者合计约 19.3 核。报告只显示地址；解析 Go 函数时使用调用树中的虚拟地址 `0x1701460` 和 `0x48cdb3`，并使用同一运行二进制的 Go PC 行号表。ray 只读入口无法打开该 root 进程的 `/proc/2535815/exe`。
- 管理员随后从该进程的可执行文件导出 `.gopclntab`。首个热点 `0x1701460` 对应 `github.com/tiktoken-go/tokenizer/codec.(*Codec).mergePairs`（v0.7.0，`codec.go:126`），第二个 `0x48cdb3` 对应 `runtime.memmove`（`memmove_amd64.s:440`）。二者展示的共同调用链为 `controller.Relay → service.EstimateRequestToken → service.CountTextToken → (*Codec).Count → (*Codec).tokenize`。调用树中的 `0x1d2073f` 映射到 `router/relay-router.go:118`，生产工作目录对应的第 116–118 行为 `POST /v1/responses` 处理函数。已确认高 CPU 的主要热点在向上游转发前的本地输入 token 预估。
- v0.7.0 的 `mergePairs` 在每轮合并中扫描当前片段的剩余候选，选择最小 rank（第 125–129 行），再从切片移除已合并的项（第 142 行），可能搬移其后的元素。片段越长且合并轮数越多，这两项开销越大。53.88% 是报告中两个热点的直接占比之和；其余样本未逐项归因。本次没有请求级 CPU 样本或输入正文，无法指定触发热点的请求、用户或内容。
- 参考图专项核实（下列时间均为北京时间）：15:47–15:52，slave 完成 9 笔 `POST /v1/images/edits`、302 笔 `POST /v1/responses`，另有 6 笔 `GET /v1/responses`。源站 Nginx 的图片编辑记录为 7 笔 499、2 笔 200。15:49:55，应用确实记录一次参考图压缩，原始 12,603,948 字节，压缩后 473,070 字节。上述窗口没有函数采样，无法量化压缩对截图当时 CPU 的贡献。
- 根据 perf 文件修改时间与采集时长，用户提供的 CPU 采样约在 16:18:08–16:18:23。16:16–16:21 的 slave 日志有 415 笔 `POST /v1/responses` 完成、1 笔 `POST /v1/images/edits` 完成。将图片编辑完成日志查至 16:26，并按请求耗时回推：16:16:07 的编辑请求耗时 30.31 秒，下一批最早约在 16:22:36 开始。在可见的已完成图片编辑请求中，没有一笔覆盖约 16:18 的 perf 采样。两个五分钟窗口均无 `POST /v1/images/generations` 完成记录。
- 本项目生图页面用 multipart `image[]` 上传参考图；Images DTO 的 `CombineText` 仅取 prompt。Responses DTO 将结构化 `input_image` 排除在文本预估之外，媒体 token 另行计算。已核对生产工作目录的两个 DTO、token counter、tokenizer 和路由文件与本地内容一致（忽略换行）。两个既有回归测试和七个临时字段对照全部通过：普通参考图、嵌套工具输出中的结构化图片、生图历史的 `result` 和 Images 的图片字段均不进入分词文本；将相同数据作为 `input_text.text`、字符串工具输出或字符串工具参数时会进入。现有采样无法识别这些文本的具体内容。

### 同日切回 master 后，slave 仍消耗约 35 核

- 北京时间 16:51–16:54，只读检查显示 Nginx 的 `newapi_backend` 指向 master / 13000。master 新进程 PID 3930351 于 16:46:27 启动。slave / 13001 仍为之前采样的 PID 2535815，两节点健康，重启计数均为 0。
- 16:44–16:52 两节点按业务访问日志及预估、选渠日志中的请求 ID 反查开始时间。slave 最晚可定位的业务请求始于 16:47:20。其在 16:49:41 完成的 Responses 请求始于 16:47:16。16:50:00–16:53:30，slave 的 Gin 完成记录只有 41 条健康检查，也未出现预估或选渠记录。master 在 16:50–16:52 完成 97 笔 Responses 请求。已进入分词但未到首条预估日志的请求不在此计数内。
- 16:52 的四段进程计数器差分中，slave 用户态为 33.05–34.86 核，内核态 0.21–0.25 核；master 用户态为 0.89–1.70 核。16:53:21、16:53:40、16:54:01 三次采样，slave 网络命名空间中本地端口 13001 均有相同的 35 条 `CLOSE_WAIT`（socket inode 和端点均相同），对端地址均为容器网络默认网关，收发队列均为零。后两段 slave 仍消耗约 35 核。连接已收到对端 FIN，尚未由本机关闭；没有请求级取证将每个 socket 和某个执行线程一一关联。
- 切流后北京时间 16:56，管理员对同一 slave PID 2535815 再次采样 15 秒。约 2.5 万个用户态样本，丢失 0，估算 CPU 时间 526.45 秒，平均 35.10 核。按运行二进制的 Go 符号表逐项解析报告中直接占比 ≥0.5% 的十个热点地址：4 个落在 `(*Codec).mergePairs`（合计 47.43%），6 个落在 `runtime.memmove`（合计 50.21%）。十项的调用栈均经 `(*Codec).tokenize → (*Codec).Count → service.CountTextToken → service.EstimateRequestToken → controller.Relay → router.SetRelayRouter.func10` 回到 `POST /v1/responses`。这条本地输入分词路径占采样用户态 CPU 的约 97.64%，折合约 34.3 核。
- 16:54:00–16:56:30（含此次采样），slave 只记录 29 条 Gin 健康检查，没有模型访问完成、预估或选渠记录；master 同期完成 151 笔 Responses 请求。Nginx 切流只影响后续路由。slave 上同步的 `tokenEncoder.Count(text)` 不接收请求 context，进入分词后无法因客户端断开而中途退出，且分词完成前不会写预估日志。这解释了旧节点在切流后持续消耗 CPU；采样不含请求 ID 或输入内容，无法把每个残留 socket 逐一对应到分词调用，也无法辨认具体文本来源。

### 分词循环的退出条件与 17:01 复核

- 对照生产符号表命中的 `tiktoken-go/tokenizer v0.7.0/codec/codec.go`。第 97–101 行为单个预分词片段的每个字节建立候选。第 125–134 行扫描剩余候选，找不到可合并项就退出。第 142 行每次合并都会把候选切片缩短一项。因此该合并循环对有限片段一定终止，但合并轮数与片段长度同阶时，反复扫描和移动切片的累计工作量可达平方级。97.64% 是这条路径在 16:56 采样中的 CPU 占比，不是某种输入内容的占比；采样没有记录片段长度或所属请求。
- 北京时间 17:01:42 和 17:01:58，slave / 13001 两次均观察到相同的 35 条 `CLOSE_WAIT` 和一个监听 socket，均无 `ESTABLISHED`。进程差分为用户态 35.03 核、内核态 0.23 核。16:50:00–17:01:32 仅有一笔模型访问完成记录；它始于 16:41:50.678，16:41:51.161 已写首条输入预估日志（90089 tokens），其后上游流于 16:56:52 结束，最后事件为 `response.failed`。该请求约 15 分钟的总耗时不能归入入口分词。此窗口没有新写出的预估或选渠记录可用于识别仍在计算的请求。

本文含内部地址和运维路径，未经要求不公开发布。实际 API Key、SSH 私钥、生产 .env 及未筛选完整日志不写入本文或 Git。

