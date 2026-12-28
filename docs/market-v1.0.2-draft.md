# P051 1.0.2 市场及仓库 About 草稿（不得提前更新线上）
已回读正式市场：plugin_id sonoff-local，category device，最新版 1.0.1，实际签名镜像索引 ghcr.io/thingspanel/thingspanel-connector-sonoff-local@sha256:18d1b4610860962e6f3f1167ce79ccdff995d6595b4c8d5bcba7e7c5239d6a5a。现有摘要如实写明只读且不下发控制，当前保留不变。新版本仓库描述待正式候选验收后由负责人更新，不先写线上。
- 名称：SONOFF OpenEdge 本地监测与开关控制
- 简介 / About 草稿：本地监测 SONOFF MINI-1GSP、PRO-2GSP 通道电量、功率与状态，提供双重明确授权后的手动开关控制和独立状态读回。控制默认关闭，受限设备地址与平台实际绑定，PRO-4GSP 不在控制范围；无任意 RPC、定时、云控或其他型号控制。
- 新版本 1.0.2；category device；license Apache-2.0 限权利人原创两型号免费范围；平台 linux/amd64、linux/arm64 以实际候选双镜像核验为准；repository https://github.com/ThingsPanel/thingspanel-connector-sonoff-local ；documentation URL 在取得确切候选源码提交后填不可变 blob 链接。
- 版本变化：新原生 scoped MQTT + 实际授权复核 + Digest 单次开关 ＋ 独立读回；控制关闭不影响遥测；未提供实物或全固件兼容承诺。stock 1.4.10 已通过合成设备对两个型号控制/monitor 列表；真实设备未验，候选镜像 digest 等真实结果后填。无 PRO-4GSP 控制。
- 当前无新版本投稿、审批回执、正式标签、正式签名或正式市场更新；不得填造数据。关于封面支持遵循资源中心官方能力的现状，不用容器镜像字段代替封面。
