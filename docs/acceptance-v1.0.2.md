# P051 1.0.2 草稿候选平台验收记录
2026-12-28，GitHub Actions 真实 stock 安装与 CE 命令链路：
- 精确测试源码 e392be371bde645638bbb7dced07e6ee92015b78；[run 52276615577 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-sonoff-local/actions/runs/52276615577)，job 161666351975 success；image publisher job 161666355191 skipped；[sanitized artifact 18041693108](https://github.com/ThingsPanel/thingspanel-connector-sonoff-local/actions/runs/52276615577/artifacts/18041693108)，解压后的 acceptance.txt SHA-256 5e0e6d654bff4e821818b84a5c9093ca6beb540dcc63fc76e51763285ba082f1。
- 独立官方 installer v1.4.10 a2c8b50b8caea78b704056494ee2a0445151c03b（前端 v1.4.10、后端与 Broker v1.4.9）；原厂 Linux AMD64 Agent SHA-256 baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656；仅本地签名测试目录及候选镜像 config sha256:0d330dbc66a4fb645396cccacc5b230446c39cd56d33b1a5a6313d5ba3fcd624。官方安装 API enabled+healthy，激活 ledger started；真实容器 UID/GID 65534:65534、只读 rootfs、cap_drop ALL、no-new-privileges、精确 CIDR。
- MINI-1GSP、PRO-2GSP 和 optout fixture 三个设备监测 real tenant API：发现/绑定、全部既有字段实时与历史、在线、解绑均 PASS。
- 官方 install config 重新激活与 broker scope refresh PASS；真实设备身份 MQTT ACL 本设备 QoS1 grant、其他 binding 和 wildcard denied；Paho 本地模拟真实 0x80→1。MINI off/on、PRO2 on/off 原生 CE durable receipt、独立合成设备指定通道状态/写计数且其他通道不变、平台最新 current/history 均 PASS。
- opted-out、cross-tenant query/command、撤销绑定全部拒绝且无合成设备变化；解绑后 revoked credential denied、deleted device command denied。无重试或失败隐藏。
- 合成设备在隔离测试网使用固定 HTTP origin + Digest SHA-256；HTTPS 真机/TLS 兼容性、真实供电负载、固件、电气保护、硬件及生产正式签名/发布均未验证。该 artifact 只说明精确原测试源的合成设备平台验收，不能用于宣称其它型号或真实设备已通过。
- 1.0.2 元数据与打包候选后续另有来源、镜像 manifest/config digest、授权文本、验证回执；版本正式发布和原 1.0.1 不受本次测试影响。
