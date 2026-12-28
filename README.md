# ThingsPanel SONOFF OpenEdge 本地监测与开关控制（TP-819-v2 P051）
免费独立插件，采用 ThingsPanel Connector Kit service-go / SDK v1.1.0，通过设备原生 OpenEdge RPC 采集 MINI-1GSP（1 通道）及 PRO-2GSP（2 通道）数据，两类设备具有不同通道索引及能量倍率。1.0.2 候选在监测基础上增加指定型号手动继电器 on/off，默认禁用，只有设备所有者、平台及独立操作员白名单均明确授权时才开启。**不支持 PRO-4GSP 控制，PRO-4GSP 采集仅为默认关闭的实验预览，未经完整型号协议及实物确认不作支持承诺；T197 不在此项目范围。**

## 安装与配置
示例 device-connector.yaml 与 plugin-catalog-entry.example.json 里的镜像与 ID 是占位；正式安装须使用实际平台签名目录及真实镜像摘要。对已有 ThingsPanel 1.4.10 受控实例配置 SONOFF_ALLOWED_CIDRS 为授权设备的精确 IP /32（IPv6 /128），拒绝 /0。设备所有者须先在设备本地网页设置正常管理员密码，不猜测、不修改认证、不降级。租户 voucher: base_url 为设备 origin、username=admin、password 为合法既有密码；interval_seconds 默认30、timeout_seconds 默认15。凭据不得入仓或写入日志。HTTP Digest SHA-256 认证不能替代传输加密；HTTP 仅在受隔离可信 LAN 使用，不能对公网开放；HTTPS 需正常有效证书（不能关闭校验）。
发现按真实 MAC/通道身份，绑定设备后通过平台读取实时及历史值、在线状态和异常，故障不伪造零值。解除绑定后应停止采集。正常监测仅调用 Sonoff.GetDeviceInfo、Switch.GetStatus、Meter.GetStatus。

## 控制（明确授权才启用）
仅 MINI-1GSP 和 PRO-2GSP 的手动 on/off。在设备绑定 CFG 内设置布尔 control_enabled=true，并由运营者在 SONOFF_CONTROL_ASSETS 配置对实际 CE 绑定 ID、租户、外层实际 device_number、目标 MAC+通道和固定 IP origin 的精确审批；空值/缺省均关闭。完整配置见 [控制配置与验收](docs/control-candidate.md)。
控制仅使用 stock CE 原生 MQTT 精确主题及固定 Boolean 方法 set_power；借助真实运行身份在变更前重新核对启用状态和授权，不接受任意 RPC/参数、toggle、定时或安全保护配置。单次合法 Digest 认证 Switch.Set 和独立新 Switch.GetStatus 读回都成功才报告 result=0。不根据请求的值伪造测量，不自动重投；无控制权限时监测继续。当前进程 24 小时按 messageId 去重，不承诺跨重启任意重放防御。故障或撤权不应宣称执行成功。
## 字段
output 0/1，active_power W（可负），voltage V，current A，frequency Hz，energy_import / energy_returned kWh，可选 day/month energy 同单位（设备不返回时不写入）。实际方向、单位、固件及真实电气负载仍须现场核验。
## 验收与发布状态
- Go race/vet/build 和独立 MQTT/控制脚本测试通过。cmd/mock-service 是合成测试模型，不是实际设备。
- [真实 stock ThingsPanel 1.4.10 合成设备控制验收记录](docs/acceptance-v1.0.2.md)：CI 52276615577 attempt 1 通过，两个型号实际 CE 原生命令、独立合成设备读回、实时/历史、拒绝跨租户、撤权、解绑与 broker ACL 均通过。测试采用隔离 LAN 中的 HTTP Digest 合成设备；不代表已验实际固件、实际电气继电器或 HTTPS 真机链路。
- 1.0.2 为独立草稿候选；现有正式资源中心和签名目录仍是 1.0.1 的监测版本。真机测试与正式发布尚未完成，禁止把候选验收错当全量型号真机认证。
## 来源与权利
原任务固定 [EVCC SONOFF](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/charger/sonoff.yaml)；[MINI-1GSP 官方 Switch 协议](https://help.sonoff.tech/docs/API_Switch)、[PRO-2GSP 官方 Switch 协议](https://help.sonoff.tech/docs/PRO-2GSP_Switch)。采用协议事实独立实现和合成测试；不复制厂家代码与文档。Apache-2.0 既有免费基础及独立 MINI/PRO2 控制增量许可范围见 LICENSE_SCOPE.md；第三方许可证和 notices、厂商 API 权利和真实设备访问权限未改变。
