# CloseManager 优雅退出管理器

## 简介

CloseManager 是一个轻量级的优雅退出协调工具，用于解决应用退出时“谁负责阻塞主线程”“如何通知各模块收尾”“如何等待清理完成”等问题。

它的核心设计思想是**两阶段退出**：

1. **优雅退出阶段**：通过 `Close()` 发出退出信号，让需要收尾的任务（A 类）自行完成清理工作。
2. **强制退出阶段**：所有 A 类任务收尾完成后，再通过 `context.CancelFunc` 强制取消只依赖 `ctx` 的后台任务（B 类）。

CloseManager **只管理 A 类任务**（需要优雅收尾的任务）。B 类任务（纯后台、无状态、无需提前准备退出的任务）不参与 CloseManager，只监听 `ctx.Done()`，由 `cancel()` 统一强制退出。

---

## 核心概念

| 类型 | 是否需要优雅收尾 | 是否使用 CloseManager | 退出方式 |
| :--- | :--- | :--- | :--- |
| **A 类任务** | 是 | 是，负责 `Add` / `Done` / `Wait` | 监听 `closer` 的退出信号，收尾后调用 `Done()` |
| **B 类任务** | 否 | 否，完全不使用 | 只监听 `ctx.Done()`，由 `cancel()` 强制退出 |

**关键约束：**

- A 类任务必须能感知 `closer` 的退出信号，不能只监听 `ctx.Done()`，否则 `wg.Wait()` 会永久阻塞。
- B 类任务绝对不要调用 `closer.Add()`，否则会重新引入死锁风险。

---

## API 说明

### 创建管理器

```go
mgr := closer.NewManager()
```

### Add

注册一个需要优雅退出的任务（A 类）。必须在启动 A 类 goroutine 之前调用。

```go
closer.Add()
```

### Done

标记一个 A 类任务已完成收尾。通常与 `defer` 配合使用。  
**注意：退出时确保需要处理的逻辑放在`defer closer.Done()`后面注册，否则不能保证逻辑完整执行**

```go
defer closer.Done()
```

### Wait

阻塞当前 goroutine，直到收到退出信号。

```go
<-closer.Wait()
```

### Close

发出优雅退出信号。可重复调用。

```go
closer.Close()
```

### WaitAll

主线程阻塞点。等待退出信号 → 等待所有 A 类任务收尾完成 → 调用 `cancel()` 强制退出 B 类任务。

```go
closer.WaitAll(cancel)
```

> 注意：`cancel()` 在 `wg.Wait()` 之后调用，因此 B 类任务不会在 A 类收尾完成前被强制中断。但这也意味着，如果某个 A 类任务只依赖 `ctx.Done()` 退出，就会造成死锁。请务必遵守“A 类监听 closer”的约束。

---

## 使用示例

```go
package main

import (
   "context"
   "fmt"
   "time"

   "github.com/Lqingzhe/go-common-tool/closer"
)

func main(){
   ctx, cancel := context.WithCancel(context.Background())
   Closer :=closer.NewManager()

   go Service(ctx, Closer, 1)

   go func() {
      fmt.Println("start waiting")
      time.Sleep(5 * time.Second)
      fmt.Println("end waiting")
      Closer.Close()
   }()

   Closer.WaitAll(cancel)
   time.Sleep(time.Second)
}

func Service(ctx context.Context, Closer *closer.Manager, input int) {
   if input == 0 {
      return
   }//模拟 启动出现异常，需直接退出

   Closer.Add()
   defer Closer.Done()
   defer fmt.Println("service prepare exit")//模拟优雅退出需要处理的任务

   ctx, cancel := context.WithCancel(ctx)
   defer cancel()

   go serviceTask(ctx)
   <-Closer.Wait()
}

func serviceTask(ctx context.Context) {
   defer fmt.Println("service exit")
   i := 0
   for {
      select {
      case <-ctx.Done():
         fmt.Println("i:", i)
         return
      default:
         time.Sleep(time.Second)
         i++
         if i%2 == 0 {
            fmt.Println("ping")
         }
      }
   }
}

```

---

## 执行流程

```text
main 启动
│
├── 创建 CloseManager
├── 启动 A 类任务（调用 Add，注册到 wg）
├── 启动 B 类任务（不注册，只监听 ctx）
│
├── 某个时刻触发 Close()
│       │
│       └── 关闭 ch，通知所有 A 类任务
│
├── WaitAll 被唤醒
│       │
│       ├── wg.Wait() 等待所有 A 类任务收尾完成
│       │
│       └── 全部完成后，调用 cancel()
│               │
│               └── B 类任务收到 ctx.Done()，退出
│
└── main 结束
```

---

## 使用规范

1. **A 类任务**：
    - 启动前调用 `closer.Add()`。
    - 使用 `defer closer.Done()` 保证收尾后注销。
    - 在任务循环中同时监听 `<-closer.Wait()` 或 `closer` 的退出信号与 `ctx.Done()`，优先响应优雅退出信号。
    - 收尾逻辑（保存状态、刷盘、通知上游等）必须在 `Done()` 之前完成。

2. **B 类任务**：
    - 不要调用 `closer.Add()`、`closer.Done()`。
    - 只监听 `ctx.Done()`，收到信号后直接退出。
    - 不需要、也不应该参与 `wg` 的计数。

3. **主线程**：
    - 只调用一次 `closer.WaitAll(cancel)` 作为阻塞点。
    - 不要在多个地方重复调用 `WaitAll`。

---

## 注意事项

- **`Close()` 可重复调用**：内部通过 `recover` 防止重复关闭 channel 导致 panic，但重复调用通常意味着逻辑问题，建议排查。
- **`cancel()` 的时机**：在 `wg.Wait()` 之后调用，确保 A 类任务先完成收尾。如果某个 A 类任务只依赖 `ctx.Done()`，会死锁，请务必遵守“A 类监听 closer”的约束。
---

## 设计边界总结

| 维度                       | 说明                                             |
|:---------------------------|:-------------------------------------------------|
| **close.Manager 管理范围** | 仅管理 A 类任务（需要优雅收尾的任务）            |
| **B 类任务**               | 完全不使用 CloseManager，只认 `ctx`              |
| **阻塞点**                 | 只有 `WaitAll` 一个                              |
| **退出信号**               | `Close()` 触发，通过 channel 广播给所有 A 类任务 |
| **强制退出**               | `WaitAll` 在所有 A 类任务完成后调用 `cancel()`   |

---