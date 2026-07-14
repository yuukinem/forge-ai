# AppleEmail 批量取件

本项目按照 [小苹果取件 API 文档](https://www.appleemail.top/api.html) 实现，是一个只依赖 Go 标准库的本地 Web 工具，支持：

- TXT 文件、拖放或粘贴批量导入邮箱
- 兼容官方格式：`邮箱----密码----client_id----refresh_token`
- 邮箱搜索、全选、删除和原格式导出
- 批量读取 `INBOX` / `Junk`
- 获取全部邮件（`/api/mail-all`）或最新邮件（`/api/mail-new`）
- 1～20 并发取件，网络错误、429 和 5xx 自动重试
- 展示邮件正文并自动提取 6 位验证码
- 自动保存 API 返回的 `new_refresh_token`

## 启动

```bash
go run .
```

浏览器访问 <http://127.0.0.1:8080>。

可用配置：

```bash
ADDR=127.0.0.1:8080
DATA_FILE=data/accounts.json
APPLEEMAIL_BASE_URL=https://www.appleemail.top
APPLEEMAIL_API_PASSWORD=可选的接口访问密码
```

也可以通过参数修改监听地址和数据文件：

```bash
go run . -addr 127.0.0.1:9090 -data ./data/accounts.json
```

## 数据安全

邮箱密码、`client_id` 和 `refresh_token` 保存在服务端的 `data/accounts.json`，文件权限为 `0600`。账户列表接口不会把这些字段下发给浏览器。默认仅监听本机地址；不要在没有额外鉴权和 HTTPS 的情况下直接暴露到公网。
