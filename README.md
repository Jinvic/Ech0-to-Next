# Ech0 to Ech0-Next

旧 Ech0 与 Ech0-Next 之间的单向增量同步服务，用作新旧版本切换期间的过渡。同一时刻只写一侧：前期旧站主写并同步到 Next，后期 Next 主写并同步回旧站。

它接收当前源站的 Echo webhook，把新增、修改、删除同步到目标站。私密帖与公开帖同等处理；源站删除后目标站跟删。历史内容请先自行导入；本服务只处理增量。正向能识别 Capsule 导入产生的稳定 ID。

当前只靠 webhook 驱动同步。服务停机、投递失败或漏事件时，不会自动补回；后续如果同一条帖再次产生 webhook，仍会按源站当前内容对齐。

同一对实例不要同时运行两个不同方向的进程。默认不存在反向实例。

最后验证版本：旧版 Ech0 `v6.0.1`，Ech0-Next `v1.0.0-rc.1`。

## 运行

```bash
cp config.example.yaml config.yaml
# 填写两端地址，并导出 token / webhook secret
export LEGACY_TOKEN=...
export LEGACY_WEBHOOK_SECRET=...
export NEXT_TOKEN=...
export NEXT_WEBHOOK_SECRET=...

go run ./cmd/ech0-to-next -config config.yaml
```

发布构建用 `just build`。编译时通过 `-ldflags -X github.com/Jinvic/ech0-to-next/internal/version.Version=...` 注入版本号；未注入时 version 为 `dev`。启动后会打印该 version，以及两端实例的版本号。`e2en -v` 或 `e2en --version` 只打印 version，不启动服务。

排查问题时把 `log_level` 设为 `debug`。此时会打印收到的完整 webhook 请求，以及发往旧站 / 新站的 API 请求。`Authorization` 等凭据会打码；文件上传的二进制体会只记录大小。

`legacy_to_next` 时，把旧实例 webhook URL 配成 `http(s)://<sync-host>:8787/hook/legacy`，secret 与 `legacy.webhook_secret` 一致。

`next_to_legacy` 时，把 Next webhook URL 配成 `http(s)://<sync-host>:8787/hook/next`，secret 与 `next.webhook_secret` 一致。Next secret 形如 `whsec_...`。

同机部署时，源站默认拒绝内网 webhook URL。旧站需要 `ECH0_EGRESS_ALLOW_PRIVATE=true`，Next 同样受出口限制；也可以把同步服务放到源站能访问的地址。

## Token 权限

`legacy_to_next`：

- 旧实例：`echo:read`、`echo:private`、`file:read`
- 新实例：`echo:read`、`echo:write`、`file:read`、`file:write`

`next_to_legacy`：

- 新实例：`echo:read`、`file:read`
- 旧实例：`echo:read`、`echo:private`、`echo:write`、`echo:delete`、`file:read`、`file:write`

启动时会校验上述权限。token 无效、过期或缺少任一必需权限时，服务会拒绝启动。反向读取 Next 私密帖时，token 需要能读到主写用户自己的私密帖。

## 切换方向

1. 停止当前同步进程。
2. 修改 `direction`，并按新方向补齐 token 权限和 webhook。
3. 使用同一份 `data_dir` 重新启动。

两个方向各自记录自己的增量起点。已建立的映射会保留，因此前期同步过的帖在切换后仍会跟随修改和删除。切换后只在新的主写端发帖和改帖。

## 端点

- `POST /hook/legacy`：旧实例 webhook，仅 `legacy_to_next` 启用
- `POST /hook/next`：Next webhook，仅 `next_to_legacy` 启用
- `GET /healthz` / `GET /readyz`：存活与就绪

## 方向

支持 `direction: legacy_to_next` 与 `direction: next_to_legacy`。

## Docker

镜像：[`jinvic/e2en`](https://hub.docker.com/r/jinvic/e2en)

```bash
cp config.example.yaml config.yaml
# 编辑 config.yaml，并导出 token / webhook secret

docker compose up -d

# 或
docker run --rm -p 8787:8787 \
  -v "$PWD/config.yaml:/app/config.yaml:ro" \
  -v "$PWD/data:/app/data" \
  -e LEGACY_TOKEN \
  -e LEGACY_WEBHOOK_SECRET \
  -e NEXT_TOKEN \
  -e NEXT_WEBHOOK_SECRET \
  jinvic/e2en:latest
```

容器内默认读 `/app/config.yaml`，数据库写到 `/app/data`。`./data` 需要能被容器内非 root 用户写入。

## 测试

```bash
go test ./...
```

## 发布

推送 git 标签（如 `0.4.0` 或 `v0.4.0`）会触发 GitHub Actions：

1. 构建并推送多架构镜像（`linux/amd64`、`linux/arm64`）到 Docker Hub。需仓库 Secrets：`DOCKERHUB_USERNAME`、`DOCKERHUB_TOKEN`。
2. 交叉编译二进制并创建 GitHub Release。Release 说明取自 [`CHANGELOG.md`](CHANGELOG.md) 中对应版本小节（如 `## [0.4.0]`）。

```bash
# 1. 更新本版本的 CHANGELOG.md
# 2. 提交后：
git tag 0.4.0
git push origin 0.4.0
```

二进制命名形如 `e2en_<version>_<os>_<arch>.tar.gz`（Windows 为 `.zip`）。
