# go-common-tool

Go 微服务通用工具库，提供 **DAO 层框架**、**自定义错误体系**、**日志封装**、**优雅退出** 四大模块，用于统一微服务中的常见基础能力。

---

## 目录

- [特性](#特性)
- [技术栈](#技术栈)
- [目录结构](#目录结构)
- [模块概览](#模块概览)
  - [commondao](#commondao)
  - [newerror](#newerror)
  - [newlog](#newlog)
  - [closer](#closer)
- [快速开始](#快速开始)
- [依赖](#依赖)

---

## 特性

- **解耦的 DAO 框架**：Service 层只需调用 `Set` / `Get` / `Update` / `Delete`，DAO 只实现接口。
- **内置缓存策略**：支持「仅 DB」「DB + 远程缓存」「DB + 远程缓存 + 本地 L1」三种模式，并防止缓存穿透。
- **上下文完整的错误**：HTTP 码、日志级别、业务错误码在错误产生阶段即确定，并支持跨 RPC 序列化传递。
- **结构化日志**：基于 zap 封装，链式调用按需附加字段，统一 `.Log()` 输出。
- **优雅退出**：可协调退出前需收尾的 goroutine，避免任务被中途打断。

---

## 技术栈

- **Go** `1.27`（泛型、`errors.AsType` 等新特性，`context` / `sync` 标准库）
- **zap** — 结构化日志
- **sonic** — 高性能 JSON 序列化（错误跨 RPC 传递）
- **gorm** — ORM，配合 **mysql** / **pgx** 驱动

---

## 目录结构

```text
common-tool/
├── commondao/          # 泛型 DAO 框架（package commondao）
│   ├── dao.go          # 核心接口与统一入口 Set/Get/Update/Delete
│   ├── get.go          # GetWithoutCache / WithCacheWithoutL1 / WithCacheWithL1
│   ├── set.go          # SetWithoutCache / SetWithCache
│   ├── update.go       # UpdateWithoutCache / UpdateWithCache
│   └── delete.go       # DeleteWithoutCache / DeleteWithCache
├── error/              # 自定义错误体系（package newerror）
│   ├── error.go        # Error 结构、MakeError、TranslateError、序列化
│   ├── error_code.go   # 分段错误码 1xxx ~ 3xxx
│   └── db_error.go     # MySQL / PostgreSQL 错误适配
├── log/                # 日志封装（package newlog）
│   ├── log.go          # InitLog 与链式日志 API
│   ├── log_tool.go     # 从 context 获取 logger
│   └── debug_log.go    # 带颜色的调试日志与标签
├── closer/             # 优雅退出管理器（package closer）
│   └── closer.go       # Manager：Add / Done / Wait / Close / WaitAll
└── go.mod
```

---

## 模块概览

### commondao

一个泛型 DAO 层基础框架，用于解耦 DAO 实现与 Service 调用。上层统一调用 `Set` / `Get` / `Update` / `Delete`，DAO 对象实现对应接口即可。

三种调用模式：

| 模式 | 说明 |
|------|------|
| `WithoutCache` | 只操作数据库 |
| `WithCacheWithoutL1` | DB + 远程缓存 |
| `WithCacheWithL1` | DB + 远程缓存 + 本地 L1（并发合并，防缓存穿透） |

```go
// DAO 内实现接口后，上层统一调用
user, exist, err := commondao.Get(ctx, dbCtx, dao)
err = commondao.Set(ctx, dbCtx, dao)
exist, err = commondao.Update(ctx, dbCtx, dao)
err = commondao.Delete(ctx, dbCtx, dao)
```

完整接口说明、L1 防穿透原理与示例见 **[commondao/README.md](./commondao/README.md)**。

---

### newerror

自定义错误类型，把 HTTP 码、日志级别、业务错误码等上下文固化在错误产生阶段，取用时统一通过 `TranslateError` 提取。

- **错误码分段**：`1xxx` 参数、`11xx` 认证、`12xx` 资源、`13xx` 业务规则、`14xx` 限流、`2xxx` 内部、`3xxx` 连接。
- **`MakeError`**：生成携带完整上下文的基础错误。
- **`TranslateError` / `AddErrorTrace`**：类型转换并追加调用路径，快速定位错误。
- **`WhetherInterrupt` / `WithContinueError`**：区分「致命错误」与「可继续错误」（如缓存/消息队列故障不阻断流程）。
- **`MarshalError` / `UnMarshalError`**：基于 sonic 序列化，解决 RPC 框架只传 `err.Error()` 丢失信息的问题。

```go
err = newerror.TranslateError(err).
    AddErrorTrace("handler:GetUser").
    SetHttpError(http.StatusNotFound, "用户不存在")

if newerror.WhetherInterrupt(err, &finalErr) {
    return finalErr
}
```

完整用法见 **[error/README.md](./error/README.md)**。

---

### newlog

基于 zap 封装的日志包，支持模块化、链式附加字段。每个方法返回新实例，最终调用 `.Log()` 输出。

```go
logger := newlog.InitLog("user-service", 1)

logger.AddTraceID(traceID).
    AddLatencyAndTime(beginTime).
    AddHttpCode(http.StatusOK).
    AddOperation("GetUser").
    AddLevel(newerror.LevelInfo).
    Log()
```

常用链式方法：`AddTraceID`、`AddLatencyAndTime`、`AddError`、`AddHttpCode`、`AddOperation`、`AddUserID`、`AddIp`、`AddLevel`。

完整 API 与 gateway / 微服务模板见 **[log/README.md](./log/README.md)**。

---

### closer

轻量级优雅退出协调工具，用于解决应用退出时「谁阻塞主线程」「如何通知各模块收尾」「如何等待清理完成」的问题，核心为**两阶段退出**：

- **优雅退出**：`Close()` 广播退出信号，A 类任务收尾完成后调用 `Done()`。
- **强制退出**：`WaitAll(cancel)` 在全部 A 类任务完成后调用 `cancel()`，强制结束只监听 `ctx.Done()` 的 B 类任务。

A 类任务（需优雅收尾）参与 `Add` / `Done` / `Wait`；B 类任务（纯后台）只监听 `ctx.Done()`，**禁止**调用 `Add`。

```go
mgr := closer.NewManager()

mgr.Add()
go func() {
    defer mgr.Done()
    mgr.Wait() // 等待退出信号
    // 收尾逻辑（保存状态、刷盘、通知上游等）
}()

mgr.WaitAll(cancel) // 主线程唯一阻塞点
```

完整两阶段退出流程、示例与使用规范见 **[closer/README.md](./closer/README.md)**。

---

## 快速开始

```bash
go get github.com/Lqingzhe/go-common-tool
```

```go
import (
    "github.com/Lqingzhe/go-common-tool/closer"
    "github.com/Lqingzhe/go-common-tool/commondao"
    newerror "github.com/Lqingzhe/go-common-tool/error"
    newlog   "github.com/Lqingzhe/go-common-tool/log"
)
```

> 四个子目录的包名分别为 `closer`、`commondao`、`newerror`、`newlog`，导入时注意使用别名。

---

## 依赖

| 依赖 | 用途 |
|------|------|
| `github.com/bytedance/sonic` | 高性能 JSON 序列化 |
| `go.uber.org/zap` | 结构化日志 |
| `gorm.io/gorm` | ORM |
| `github.com/go-sql-driver/mysql` | MySQL 驱动 |
| `github.com/jackc/pgx/v5` | PostgreSQL 驱动 |
