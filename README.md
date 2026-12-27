# 米家摄像头云端接入 ThingsPanel

[在 ThingsPanel 资源中心查看米家摄像头云端事件的接入说明](https://r.thingspanel.cn/marketplace/plugins/device/mijia-camera-cloud)

读取**中国区普通米家摄像头的云看家事件元数据**。复用用户已合法授权的米家会话，不提供登录、验证码处理、会话续期或设备控制。首版一个接入点配置一台摄像头，型号需包含 `.camera.`，例如 `chuangmi.camera.ipc019`；示例型号仅说明配置格式，没有真实设备兼容性验收。

## 能力与边界

- `Schema()`：提供中文配置表单，凭据字段标为密码并设置 `writeOnly`。
- `Discover(ctx, cfg)`：验证配置并实际读取完整事件窗口，成功后返回配置中的 DID；不是账号摄像头清单自动发现。
- `Collect(ctx, cfg)`：通过 `/common/app/get/eventlist` 读取事件，按设备 DID 返回数值遥测。只发起只读 GET 请求。
- 云端响应支持 JSON、RC4-drop1024 加密 Base64，以及加密后 gzip；严格验证信封、列表、事件和分页。单页 50 条，最多 20 页，按 `isContinue` 与递减 `nextTime` 翻页，不因不足 50 条提前结束。
- 不支持门铃、门锁、猫眼、非中国区、实时画面、录像/图片下载、存储卡回看、云服务购买或摄像头在线状态探测。

这是米家 App 使用的私有接口，厂商变更、账号权限、机型、地区、云服务订阅和事件保留策略可能影响可用性。没有事件只能说明本次窗口没有返回事件，不能证明摄像头离线或正常工作。

## 配置

从用户自己的现有授权会话获取以下字段；`service_token` 与 `ssecurity` 必须来自同一次、同一服务的配对会话。不要填写账号密码、passToken，插件不会自动换票。

| 字段 | 含义 |
| --- | --- |
| `source_id` | 接入点唯一编号，绑定后保持不变；不同来源使用不同编号 |
| `did` | 有权访问的摄像头 DID |
| `model` | 原始型号，含 `.camera.` |
| `name` | 可选显示名称，默认使用型号 |
| `user_id` / `c_user_id` | 授权会话的 userId / cUserId |
| `device_id` / `user_agent` | 授权会话的 deviceId / UA，不是摄像头 MAC |
| `service_token` | 授权会话 serviceToken |
| `ssecurity` | 配对会话密钥，标准带填充 Base64，解码 16–64 字节 |
| `lookback_seconds` | 事件统计窗口，默认 300，范围 30–86400 |
| `timeout_ms` | 一次 Discover/Collect 的全部请求总超时，默认 10000，范围 100–12000 |

平台旧表单传入的数值字符串会转为数值。`remote_id` 由发现设备时写入设备协议配置，必须等于 DID；设备编号由接入点编号与 DID 生成稳定摘要。

生产构建只连接以下固定 HTTPS 主机，使用系统证书验证，不跟随重定向，不使用环境代理：

1. `https://business.smartcamera.api.io.mi.com`
2. `https://app.business.smartcamera.api.mijia.tech`

首次请求失败时尝试第二个主机，后续分页固定成功主机，总超时始终有效。生产构建拒绝 `sim_endpoint`，没有关闭 TLS 验证或任意端点覆盖。凭据只用于授权请求，不写入日志、发现结果或遥测；错误省略请求 URL 和云端原始报文。平台负责接入点凭据的存储与权限管理；表单遮盖不等于平台已加密存储。运行时需要保护平台配置和进程内存。

## 数值遥测

| 字段 | 单位与语义 |
| --- | --- |
| `event_count` | 窗口内去重后的事件数 |
| `alarm_count` | 上述事件中明确 `isAlarm=true` 的条数 |
| `total_duration_seconds` | 所有事件 `duration` 之和，秒 |
| `window_seconds` | 本次配置的统计窗口秒数 |
| `latest_event_time_ms` | 最新事件 UTC Unix 毫秒，仅非空窗口返回 |
| `latest_duration_seconds` | 最新事件时长，秒，仅非空窗口返回 |

时间支持 `createTime`，缺失时依次读取 `time`、`timestamp`，小于 100 亿的正整数按秒转换。事件优先按 `fileId` 去重；缺失时使用时间与事件类型组合，故该种上游响应无法区分同毫秒同类型的多条事件。冲突重复、缺少时间/时长/告警标记、越界时间、缺少列表或 `isContinue`、无进展分页、超过页数上限都返回错误，整次不产生读数。可适当缩小窗口解决分页超限。

只有云端明确返回空数组且确认不再分页，才输出事件数、告警数与时长为 0；不伪造“最后事件”。窗口按每次读取的当前 UTC 时间滚动，重叠窗口会重复计入相同事件，不能将多次采集值累加作为全天总量。继承运行时每 10 秒采集，云端节流时应由部署方调整轮询策略；429/认证失败不产生成功读数。运行时发布的在线状态代表采集链路成功，不代表摄像头自身在线。

## 测试与本地模拟验收

仅需要 Go 和 Python3 标准库；不需要真实账号、硬件、第三方 Python 包或额外服务。

```sh
GOMAXPROCS=2 go test ./...
GOMAXPROCS=2 go test -tags tpsim ./...
```

独立模拟器监听 `0.0.0.0:8080`：

```sh
python3 live/sim.py
```

在第二个终端运行完整 `Discover` / `Collect` 验收：

```sh
TP_SIM_CASE_ENDPOINT=http://127.0.0.1:8080 GOMAXPROCS=2 go test -tags tpsim -run '^TestLiveCase$' -v .
```

`live/case.json` 包含纯演示凭据、DID、非空数值预期和验收边界。容器网络中为模拟器分配别名 **`sim-mijia-camera-cloud`**，可直接使用 case 的 `http://sim-mijia-camera-cloud:8080`；本机验收用上面的 loopback 覆盖，不修改系统 DNS 或 hosts。测试端点仅在显式 `tpsim` 构建接受，限制为该模拟主机名或 loopback IP，必须 HTTP 并显式指定端口。

模拟器独立校验两层签名、授权 Cookie、nonce、请求字段和分页游标；默认返回两页 RC4 加密 gzip 事件，预期 2 条、告警 1 条、总时长 18.5 秒、最新时长 6.5 秒。可用 `--mode empty`、`--mode unauthorized`、`--mode malformed` 检验空窗口、401、结构错误；后两种模式的 live 正例验收应失败。它从不记录包含会话参数的 URL。

## 构建和部署

```sh
go build -o build/mijia-camera-cloud .
```

生产构建不要添加 `tpsim`。沿用本仓库 Go SDK、Dockerfile 和 `device-connector.yaml`。启动至少需要 `CONNECTOR_SERVICE_IDENTIFIER`、`CONNECTOR_INSTANCE_ID`，完整平台接入按运行时设置 `THINGSPANEL_BACKEND_URL`、`TP_PLUGIN_RUNTIME_TOKEN`、`TP_MQTT_BROKER`。`plugin-catalog-entry.example.json` 中的镜像摘要仅作占位，安装时请使用资源中心提供的版本。

已使用[模拟用例](live/case.json)验证云事件信息读取。真实小米账号与摄像头尚未实测，平台绑定后能否在设备详情中看到事件数据仍待验证。

## 许可证与归属

GPL-3.0-only。协议逻辑参考并移植自 Feiyudevs/MiHomeHub 提供的本地源文件，提交 `a73bd5937b8a4578ea0eda41739b5fb4fdfba292`，Copyright (C) 2026 Feiyu。修改与来源见 `NOTICE`，完整许可证见 `LICENSE`。
