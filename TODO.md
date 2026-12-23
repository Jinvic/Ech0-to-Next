# TODO

初版只靠 webhook 同步。下面这些补洞能力以后有需要再做，现在不实现。

## 轻量补洞

- 启动时或手动触发一次扫描，不要做定时全量对账。
- 用旧站 `POST /api/echo/query` 分页扫描 `created_at >= started_at` 的增量窗口。
- 用列表结果做内容哈希比对和删除检测，避免对每条已映射帖单独 `GET /api/echo/{id}`。
- 历史未映射帖仍然只做 Capsule ID 探测；Next 上已有才建立映射，不补发未导入的历史帖。
