# Huawei Exporter

通过 SNMP v2c 轮询交换机和路由器。每次 Prometheus 抓取只查询一台设备。设备需支持 SNMPv2-MIB 的 sysUpTime 和 IF-MIB 的 ifOperStatus、ifHCInOctets、ifHCOutOctets。没有 64 位计数器的老设备暂不支持。未在真实华为设备上验证。

## 部署

1. 编辑 devices.yml，把示例 IP 替换为设备管理地址。设备 ID 仅用字母、数字、下划线和连字符。端口默认 UDP 161。同步修改 prometheus.yml 的 huawei 任务 targets。
2. 在 PowerShell 运行 `Copy-Item .env.example .env`，为每台设备填写只读团体字。v2c 使用明文，请限制在可信管理网络，并确认设备 ACL 允许容器实际出口地址访问。不要提交 .env。
3. 使用 Linux 容器模式运行 `docker compose up -d --build`。修改配置后运行 `docker compose up -d --force-recreate`。
4. 打开 http://127.0.0.1:9090/targets 查看抓取状态。在 Prometheus 查询 `huawei_up` 确认每个 instance 的值为 1。也可直接访问 http://127.0.0.1:9116/probe?target=edge01 。

## 指标与排障

- /healthz 仅检查 HTTP 服务，/metrics 提供 Go 和进程指标。/probe 只允许配置中的 ID，未知设备返回 404。设备标签 instance 由 Prometheus 添加。
- 单次 SNMP 请求超时 2 秒，重试一次，单台采集上下文限时 10 秒。最多同时采集 16 台，满载返回 503。大规模部署可按设备组拆分实例。
- `up{job="huawei"} == 0` 表示 HTTP 抓取失败。若 HTTP 成功但 `huawei_up == 0`，用 `docker compose logs exporter` 检查网络、团体字、MIB 权限和自定义 OID。任一必需查询失败即丢弃本次设备数据，保留成功标志和耗时 huawei_scrape_duration_seconds。
- huawei_uptime_seconds 表示 SNMP 管理子系统运行秒数。huawei_interface_oper_status 按 if_index 区分接口，1 为 up，2 为 down。
- 获取接口入站比特率可查询 `8 * rate(huawei_interface_receive_bytes_total[5m])`。出站使用 huawei_interface_transmit_bytes_total。

## 华为专有指标

在 devices.yml 对应设备下取消 scalars 示例的注释可采集接口数量。按型号和 VRP 版本确认 CPU、内存的完整数字 OID 和实例索引后，可按相同格式添加。键为字母或下划线开头的英文标识符，导出为 huawei_custom_ 加键名，保留原值和原单位，类型为 Gauge。每项单独 GET，不自动遍历板卡。

## 本地开发

使用 Go 1.25.5 或更高版本。将 community_env 对应的变量设置到进程环境中，本地程序不会自动加载 .env。

```powershell
go test -cover ./...
go vet ./...
go run . -config devices.yml -listen 127.0.0.1:9116
```

测试使用本地 UDP 模拟设备，不需要真实团体字。
