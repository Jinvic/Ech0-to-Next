# Changelog

本项目的重要变更记录于此。格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

All notable changes to this project are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.4.0] - 2026-12-26

### 新增

- GitHub Actions：推送与 Pull Request 运行测试；推送版本标签时交叉编译二进制并创建 GitHub Release
- Docker 镜像 `jinvic/e2en`，含 Dockerfile 与 docker-compose.yml；推送版本标签时发布 `linux/amd64`、`linux/arm64`

---

### Added

- GitHub Actions: run tests on push and pull request; cross-compile binaries and create a GitHub Release on version tags
- Docker image `jinvic/e2en`, with Dockerfile and docker-compose.yml; version tags publish `linux/amd64` and `linux/arm64`

## [0.3.0] - 2026-12-26

### 新增

- 编译时通过 `-ldflags` 注入 version；启动时打印该值；`-v` / `--version` 只打印 version
- 启动时打印对接的旧站与 Ech0-Next 实例版本

### 变更

- 按产品合并 legacy / next 客户端，读写与 webhook 放在同一包内
- 附件快照字段改为 `FileID`，内容哈希键改为 `file_id`
- `FileMatches` 成为 Sink 必选方法
- 去掉开发期不再需要的 0.1 schema 兼容、未使用校验与补洞 TODO
- README 记录最后验证版本：旧版 Ech0 `v6.0.1`，Ech0-Next `v1.0.0-rc.1`

### 注意

- 哈希键与 `file_map` schema 已变，升级后需删库重建

---

### Added

- Inject version at link time and print it at startup; `-v` / `--version` print version only
- Log connected legacy and Ech0-Next instance versions at startup

### Changed

- Merge legacy / next clients by product, keeping read, write, and webhook code in one package
- Rename the attachment snapshot field to `FileID` and the content-hash key to `file_id`
- Make `FileMatches` a required Sink method
- Drop unused 0.1 schema compatibility, unused helpers, and the deferred catch-up TODO
- Record last verified versions in the README: legacy Ech0 `v6.0.1`, Ech0-Next `v1.0.0-rc.1`

### Notes

- Hash keys and the `file_map` schema changed; rebuild the database after upgrade

## [0.2.0] - 2026-12-26

### 新增

- `next_to_legacy` 反向增量同步
- 同一份数据库可在停机后切换方向；两个方向各自记录 `started_at`

### 修复

- 接受 Next protojson 把 int64 编码成 JSON 字符串，否则带附件的反向同步会失败
- 同一条帖的失败任务重入队时合并，避免撞上 pending 唯一索引
- 反向同步上传旧站文件时带上 `category`，图片才能在时间线显示；已映射但 category 不匹配的文件会重新上传

### 变更

- 映射表改为固定的 legacy / next ID，不再使用 source / target 列名

---

### Added

- `next_to_legacy` reverse incremental sync
- Switch direction on a shared database after stopping the process; each direction keeps its own `started_at`

### Fixed

- Accept Next protojson int64 values encoded as JSON strings, which previously blocked reverse sync of posts with attachments
- Coalesce failed job requeues for the same echo so they no longer violate the pending unique index
- Send legacy upload `category` so synced images render; reupload mapped files whose category no longer matches

### Changed

- Store mappings with fixed legacy / next IDs instead of source / target columns

## [0.1.0] - 2026-12-23

### 新增

- 旧 Ech0 到 Ech0-Next 的单向增量同步：接收 webhook，在 SQLite 中保存映射与队列，把新增、修改、删除写到目标站
- 启动时校验两端 token 权限，缺少必需 scope 时拒绝启动
- `log_level=debug` 时打印 webhook 与出站 API 请求，并打码凭据
- `justfile` 用于本地交叉编译

### 修复

- Next 更新时省略不可变的 `kind`
- Next 更新时发送明确的 `updateMask`，避免扩展卡片被静默跳过
- Next 重新上传文件时带上必填的 `storage`

### 变更

- 去掉定时全量对账，只靠 webhook 驱动同步

---

### Added

- One-way incremental sync from legacy Ech0 to Ech0-Next: receive webhooks, persist mappings and jobs in SQLite, and apply creates, updates, and deletes on the target
- Check token scopes at startup and refuse to start when a required scope is missing
- Log webhook and outbound API requests at `log_level=debug`, with credentials redacted
- `justfile` for local cross-platform builds

### Fixed

- Omit immutable `kind` from Next echo updates
- Send an explicit `updateMask` on Next echo updates so extension cards are not silently skipped
- Send required `storage` when reuploading files to Next

### Changed

- Drop periodic reconcile and rely on webhooks
