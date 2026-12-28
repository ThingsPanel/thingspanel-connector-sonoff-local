# P051 受限继电器控制增量候选（尚未发布）
基线：正式兼容版本 1.0.1 源提交 4b881515c2c779060d3d788ef17e9f68e2c3ce3d。原任务 TP-819-v2 P051 全部免费；T197 PRO-3PCT120 只读 PR #1 不在此范围。保持旧版发布、镜像、目录、许可范围不变。控制增量仅限既有已验模拟的 MINI-1GSP / PRO-2GSP，明确排除其它型号、PRO-4GSP、配置、定时、开关反转、修改安全保护或控制其它电器。

## 精确原厂证据
2026-12-28 通过 SONOFF 官方 OpenEdge 页面进入实际开发协议，拉取相关型号页面并核阅内容：
- [MINI-1GSP Switch](https://help.sonoff.tech/docs/API_Switch)：Switch.Set 的 id 从1开始、on 是布尔值；GetStatus 返回 id/on。
- [PRO-2GSP Switch](https://help.sonoff.tech/docs/PRO-2GSP_Switch)：Switch.Set 的 id 从0开始、on 是布尔值，GetStatus 返回 id/on。
- [MINI RPC frame](https://help.sonoff.tech/docs/API_RPCProtocol)；[PRO RPC frame](https://help.sonoff.tech/docs/PRO-2GSP_RPCProtocol)：成功 result 对象 （Switch.Set 示例为空）；关联 id/src/dst，error 与 result 互斥。
- [MINI Authentication](https://help.sonoff.tech/docs/API_Authentication)；[PRO Authentication](https://help.sonoff.tech/docs/PRO-2GSP_Authentication)：两类使用 SHA-256 Digest；PRO HTTP RPC 设备信息也要求该认证。要求设备所有者已手动设置正常密码，不自动设置认证、不降级。未获得真实在役固件/版本、物理继电器验证；仅支持与文档所述接口一致的固件。

## 安装与控制（待平台验收）
保持实际官方签名镜像/版本配置，候选不得直接按旧 1.0.1 发布。上游配置与既有 voucher 一致。每个绑定 CFG 加布尔值 control_enabled，默认 false；没有自动设置。仅服务运营者在受隔离的准许 LAN、明确安全负载和合法物主授权下，可在候选插件 env 填独立白名单：
```json
{
  "actual-platform-binding-uuid":{
    "tenant_id":"actual-tenant-uuid",
    "device_number":"svc-actual-platform-number",
    "remote_id":"aabbccddeeff/channel:1",
    "endpoint":"http://192.0.2.10:80"
  }
}
```
以上为文档占位地址，不是任何设备。JSON 放入 SONOFF_CONTROL_ASSETS；空值默认禁用。device_number 是 CE 数据库外层实际号，不是发现时生成的 sonoff-* 标识。另配置 SONOFF_ALLOWED_CIDRS 精确授权目标 /32（或 IPv6 /128）。URL 必须是精确固定 IP origin、禁止 DNS/跳转/代理、凭据不得出现在白名单。仅真实绑定 ID、租户、平台设备号、MAC+逻辑通道、IP origin 完全匹配，设备已 active/enabled 且平台 runtime token 请求成功时才订阅；服务端独立提供 device MQTT voucher username。
- CE stock 主题 plugin/sonoff-local/devices/command/<actual-platform-number>/<messageId>，QoS1，唯一命令 {"method":"set_power","params":{"value":true}} 或 false。拒绝额外字段/重复键/任意 ID、非布尔、保留消息、DUP、重复消息号、交叉绑定。不会监听 SDK unauthenticated HTTP command callback。默认 clean session，无离线命令积压。
- 同绑定和设备物理目标严格一致。新命令先发 RuntimeToken 授权查 stock access/list，确认外层 active/enabled + tenant + device number + 原 binding + voucher 和 protocol opt-in。独立预读实际设备身份（MAC/model/认证状态）以及组件状态；只在读方法取到 Digest challenge，临近变更再次授权；一次认证 Switch.Set，无未经认证的写入、无重试；核对官方空 result 的 id/src/dst，再独立 GetStatus 核对真实 id/on。授权取消、认证拒绝、无效状态、超时、设备返回错误时不宣称成功。解绑/改绑/对账失败取消 in-flight 控制；回执前第三次确认授权。
- 结果主题 devices/command/response/<messageId> {result:0/1}；0 仅代表已获合法 ACK 且独立读回值相同；不是电气负载断/通的真实传感器证明。遇撤销/重复/连接故障不发送可能串给别人的回执。遥测仍由正常 poll 上报，绝不以命令值伪造测量。
- 命令去重在当前进程 24 小时内、上限4096条，容量满失败关闭；跨进程持久化去重未实现，不能承诺跨重启任意重放防御。实际 CE 要使用唯一 messageId、不重投已确认命令，设备控制仍须 operator opt-in。无自动重试。单 origin 同时最多一个控制，四个全局 worker，无待执行队列。

## 实际测试范围
Go race、全部现有采集合成回归、独立模拟控制夹具：MINI 通道1、PRO 逻辑1/2 的正确索引；错误通道、错误型号、拒绝授权、无认证 mutation、HTTP/RPC 错误、错误 ack、重复键、读回值不符；严格报文、绑定/租户/token/实际 CE 号/状态与 opt-in、重复行、撤销租约。实际 loopback Mosquitto MQTT 和合成 SDK 服务验证 stock topic、Bearer 请求、正确 ACK、重复消息不执行和撤销后无动作。Mosquitto 仅模拟 MQTT wire，非 stock CE 认证 ACL；不访问生产服务，未访问真机。平台实际命令链验收于 2026-12-28 完成，见 docs/acceptance-v1.0.2.md；硬件独立验证及正式发布审核仍待办。

## Stock v1.4.10 验收工作流（候选，已通过合成设备平台实际验收）
隔离分支在核对 main f67aaf697bcee210f99cd99a26c9b4d3697e567b 后重放已发布 stock 1.0.1 的兼容提交与控制增量；两基线没有 Go 或许可文本差异。既有 read-only 兼容工作流和旧测试脚本保留。相同已注册 `acceptance-v1410.yml` 增加仅候选分支可触发的 `control-acceptance` job，独立 contents:read、仅构建本地镜像、无 registry/market 写入。Linux ephemeral runner 固定 v1.4.10 官方安装树、AMD64 官方 Agent SHA、专用本地签名试验目录。
- 初次按空控制白名单安装，检查 required CIDR/禁止 /0、实际非 root 激活和镜像策略。三份模拟设备授权绑定并验收原有全部数值、历史、在线；第三份真实能写的 PRO2 fixture 专作不授权反例。
- 通过官方 install config 更新确切两绑定的 control assets，验证运行镜像与注入的确切配置；broker scope 更新。真实 CE-issued device MQTT credential 验证自己的 QoS1 scope grant、外国绑定及通配 scope 0x80 denial。Paho 回执 Error()==nil 不能代替实际 QoS1；如 scope 尚未同步，后续轮询重试订阅且不妨碍监测。
- 两个型号经真正 CE native command API，获取并查询 durable command receipt；独立 fixture observer 验证各自精确通道实际变化仅一次、其它通道不受影响；同时通过真实 tenant API 检查 fresh current 和历史记录。控制前后原遥测链独立验证。
- opted-out binding、foreign tenant、撤销 protocol opt-in 的命令都必须不成功且独立 fixture 未变化；最终原生解绑后刷新 broker scope，旧 credential/command scope 不再获得命令权限，删除 ID 的 command 不可提交。仅上传硬编码通过/失败门槛，真实凭据及原始日志不上传。
- 本地已验实际控制 fixture（显式 lab flag，observer 仅 loopback）、独立 TCP MQTT SUBACK 0x80→1 测试、真实 loopback MQTT 与 mock SDK API、Go race/vet/build、Python/Bash/JSON/YAML 静态。实际 stock CI 52276615577 attempt 1 通过，测试源 e392be371bde645638bbb7dced07e6ee92015b78，见 docs/acceptance-v1.0.2.md；无真机/正式发布。源代码增量授权详见 LICENSE_SCOPE.md，准许 draft-only 验证；不能把这个测试定义当成测试结果。
