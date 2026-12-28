# ThingsPanel SONOFF OpenEdge 本地只读采集 (TP-819-v2 P051)
免费独立插件，采用 Connector Kit service-go / SDK v1.1.0，读取厂家设备 OpenEdge RPC。MINI-1GSP (1 channel) 与 PRO-2GSP (2 channels) 用不同的索引及能量倍率。PRO-4GSP 仅为默认关闭的预览，必须由厂商或现场核验协议和倍率后才可启用；不能称三型号真机兼容。
## 安装
本地或受控 ThingsPanel v1.4.10 实例使用 device-connector.yaml 与 plugin-catalog-entry.example.json（镜像是示例占位，正式安装需真实镜像和签名目录）。配置 SONOFF_ALLOWED_CIDRS 为授权设备精确 IP /32，不接受全局开放。设备本地 Web 页面设置合法管理员密码。租户接入点 voucher 中 base_url 是设备 origin，username=admin，password=设备既有授权密码；interval_seconds 默认30，timeout_seconds默认15。不要提交真实密码至 Git 或日志。仅固定 POST /rpc 的 Sonoff.GetDeviceInfo、Switch.GetStatus、Meter.GetStatus，绝不发送写入或开关控制；HTTP Digest SHA256 需合法凭据，不猜测、不修改设备认证。HTTP 未加密链路应仅用于受控可信 LAN。
发现设备按真实 MAC/通道身份，选择绑定、配置只读物模型字段；有效数据应从 API 当前及历史读取，故障不伪造零值。解除绑定，检查停止采集及在线状态。
## 字段
output 0/1，active_power W（可负），voltage V，current A，frequency Hz，energy_import / energy_returned kWh，可选 day/month energy 同单位（设备不返回时不写入）。实际方向、单位和型号固件须现场核验。
## 测试
go test -race ./... ; go vet ./... ; go mod verify。可用 cmd/mock-service 合成模拟设备，绝非实物。CI 独立固定 v1.4.10 合成 MINI/PRO2 fixture 真实平台安装、发现绑定、当前历史、在线与解绑待跑；无真机测试、镜像或市场发布。
## 来源与权利
任务固定 evcc 458a0261dd771587cf944ce4dc2971eade9f9942 [SONOFF](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/charger/sonoff.yaml) 明确三型号、RPC 和本地用户设置密码。实现用只读方法及独立模拟，来源协议事实；原始 P001 Apache、SDK 精确许可及依赖保留在 licenses/、LICENSE、NOTICE，当前只读免费基础的 ThingsPanel 自有新增代码已明确采用 Apache-2.0；第三方许可和厂商授权不变。发布市场前确认厂商真实固件适配。

## 1.0.1 stock installer compatibility test-only candidate
Exact licensed baseline 45cc856fbe7bb940e280670e48f0b21719ee306f; no production Go source changes. Required operator-approved SONOFF_ALLOWED_CIDRS without defaults; /0 rejected; image UID:GID 65534:65534. Only unique test-only candidate tag. No approved main/tag, marketplace submission or production signing changed. MINI-1GSP and PRO-2GSP only; PRO-4GSP not validated.
