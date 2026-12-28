# ThingsPanel SONOFF OpenEdge 本地监测与开关控制（TP-819-v2 P051）
免费独立插件，采用 ThingsPanel Connector Kit service-go / SDK v1.1.0，通过设备原生 OpenEdge RPC 采集 MINI-1GSP（1 通道）及 PRO-2GSP（2 通道）数据，两类设备具有不同通道索引及能量倍率。1.0.2 在监测基础上增加指定型号手动继电器 on/off，默认禁用，只有设备所有者、平台及独立操作员白名单均明确授权时才开启。**不支持 PRO-4GSP 控制，PRO-4GSP 不在正式支持范围，采集仅为默认关闭、未经实物确认的实验预览；T197 不在此项目范围。**

## 安装与配置
从 ThingsPanel 1.4.10 官方签名目录安装 1.0.2，按实际架构选择 AMD64/ARM64 镜像，以非 root 身份运行。示例清单的镜像或 ID 为占位，不用于正式安装。管理员必须配置 `SONOFF_ALLOWED_CIDRS` 为授权设备精确 IP /32（IPv6 /128），无默认值，拒绝 /0。设备所有者须先在设备本地网页设置正常管理员密码，不猜测、不修改认证、不降级。租户 voucher: base_url 为设备 origin、username=admin、password 为合法既有密码；interval_seconds 默认30、timeout_seconds 默认15。凭据不得入仓或写入日志。HTTP Digest SHA-256 认证不能替代传输加密；HTTP 仅在受隔离可信 LAN 使用，不能对公网开放；HTTPS 需正常有效证书（不能关闭校验）。
发现按真实 MAC/通道身份，绑定设备后通过平台读取实时及历史值、在线状态和异常，故障不伪造零值。解除绑定后应停止采集。正常监测仅调用 Sonoff.GetDeviceInfo、Switch.GetStatus、Meter.GetStatus。

## 控制（明确授权才启用）
仅 MINI-1GSP 和 PRO-2GSP 的手动 on/off。在设备绑定 CFG 内设置布尔 control_enabled=true，并由运营者在 SONOFF_CONTROL_ASSETS 配置对实际 CE 绑定 ID、租户、外层实际 device_number、目标 MAC+通道和固定 IP origin 的精确审批；空值/缺省均关闭。完整配置见 [控制配置](docs/control-candidate.md)。
控制仅使用 stock CE 原生 MQTT 精确主题及固定 Boolean 方法 set_power；借助真实运行身份在变更前重新核对启用状态和授权，不接受任意 RPC/参数、toggle、定时或安全保护配置。单次合法 Digest 认证 Switch.Set 和独立新 Switch.GetStatus 读回都成功才报告 result=0。不根据请求的值伪造测量，不自动重投；无控制权限时监测继续。当前进程 24 小时按 messageId 去重，不承诺跨重启任意重放防御。故障或撤权不应宣称执行成功。
## 字段
output 0/1，active_power W（可负），voltage V，current A，frequency Hz，energy_import / energy_returned kWh，可选 `day_energy_import` / `day_energy_returned` 和 `month_energy_import` / `month_energy_returned`，同为 kWh（设备不返回时不写入）。实际方向、单位、固件及真实电气负载仍须现场核验。
## 开发与参考
- [ThingsPanel 1.4.10 合成设备监测和控制验证记录](docs/acceptance-v1.0.2.md) 记录两款设备的实际平台控制、独立状态回读及授权边界；实际型号、固件、电气负载和网络兼容性须现场核对。
- 1.0.2 正式版本提供上述精确型号的监测及授权开关；请按实际型号、固件、HTTPS/HTTP 网络和非关键负载条件核对兼容性，不扩大到其他型号。
## 来源与权利
原任务固定 [EVCC SONOFF](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/charger/sonoff.yaml)；[MINI-1GSP 官方 Switch 协议](https://help.sonoff.tech/docs/API_Switch)、[PRO-2GSP 官方 Switch 协议](https://help.sonoff.tech/docs/PRO-2GSP_Switch)。采用协议事实独立实现和合成测试；不复制厂家代码与文档。Apache-2.0 既有免费基础及独立 MINI/PRO2 控制增量许可范围见 LICENSE_SCOPE.md；第三方许可证和 notices、厂商 API 权利和真实设备访问权限未改变。
