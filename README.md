# Ech0 to Ech0-Next

旧 Ech0 实例到 Ech0-Next 的单向增量同步服务。

它接收旧实例的 Echo webhook，把新增、修改、删除同步到新实例。私密帖与公开帖同等处理；源站删除后目标站跟删。历史内容请先在新实例自行导入 Capsule，本服务只处理增量，并能识别 Capsule 导入产生的稳定 ID。

当前只靠 webhook 驱动同步。服务停机、投递失败或漏事件时，不会自动补回；后续如果同一条帖再次产生 webhook，仍会按源站当前内容对齐。轻量补洞见 [TODO.md](TODO.md)。

## 运行

```bash
cp config.example.yaml config.yaml
# 填写两端地址，并导出 token / webhook secret
export LEGACY_TOKEN=...
export LEGACY_WEBHOOK_SECRET=...
export NEXT_TOKEN=...

go run ./cmd/ech0-to-next -config config.yaml
```

排查问题时把 `log_level` 设为 `debug`。此时会打印收到的完整 webhook 请求，以及发往旧站 / 新站的 API 请求。`Authorization` 等凭据会打码；文件上传的二进制体会只记录大小。

在旧实例把 webhook URL 配成 `http(s)://<sync-host>:8787/hook/legacy`，secret 与 `legacy.webhook_secret` 一致。

同机部署时，旧 Ech0 默认拒绝内网 webhook URL，需要设置 `ECH0_EGRESS_ALLOW_PRIVATE=true`，或把同步服务放到旧站能访问的地址。

## Token 权限

旧实例：`echo:read`、`echo:private`、`file:read`

新实例：`echo:read`、`echo:write`、`file:read`、`file:write`

启动时会校验上述权限。token 无效、过期或缺少任一必需权限时，服务会拒绝启动。

## 端点

- `POST /hook/legacy`：旧实例 webhook
- `GET /healthz` / `GET /readyz`：存活与就绪

## 方向

当前只实现 `direction: legacy_to_next`。`next_to_legacy` 已预留，启动时会拒绝。

## 测试

```bash
go test ./...
```
