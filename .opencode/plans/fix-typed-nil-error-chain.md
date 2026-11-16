# 修复 `TranslateError(raw).AddErrorTrace()` 的 typed-nil 问题

## 一、结论（直接回答问题）

**不可能三者兼得。** Go 的硬规则：接口值 == nil 要求「动态类型」和「动态值」同时为 nil。
只要 `AddErrorTrace` 的静态返回类型是具体类型 `*Error`，那么：

```go
var err error = TranslateError(raw).AddErrorTrace(t) // 静态类型 *Error
```

raw==nil 时表达式是 `(*Error)(nil)`，赋给 `error` 必然得到**非 nil 接口**，下游 `if err != nil` 全误判。
这一点无法用任何技巧绕过（不能给 `error` 加方法、不能拦截 `!=`、泛型/别名均无效）。

调用点一字不改的前提下，**唯一**能让赋值得到真正 nil 的办法：
**让链尾表达式的静态类型变成接口类型**。

你排除的「返回 `error`」会破坏链式调用（`AddErrorTrace(a).AddErrorTrace(b)`、`MakeError(..).AddErrorTrace(..).SetHttpError(..)` 编译不过）。
因此正确解法是：**返回自定义接口** —— 调用点完全不变，链式能力完整保留。

## 二、关键设计原则

| 角色 | 函数 | 返回类型 | 原因 |
|---|---|---|---|
| 链起点 | `TranslateError` / `MakeError` / `MakeKafkaError` | **保持 `*Error`** | `TranslateError(nil)` 返回 typed nil，只有在具体类型上方法调用才安全（nil receiver + nil 检查）。若起点返回接口且返回 nil 接口，`TranslateError(nil).AddErrorTrace(t)` 会直接 panic |
| 链续点 | `AddErrorTrace` / `SetHttpError` / `WithContinueError` | **改为 `ErrorChain` 接口** | nil receiver 时 `return nil` 产出真正的 nil 接口 → 赋给 `error` 即 nil |
| 终态 | `MarshalError` | 已返回 `error` | 已 nil 安全，保持一致 |

新增接口（`error.go`）：

```go
type ErrorChain interface {
	error
	AddErrorTrace(trace string) ErrorChain
	SetHttpError(httpCode int, httpMessage string) ErrorChain
	WithContinueError() ErrorChain
	MarshalError() error
}
```

## 三、改动清单

### 1. `error/error.go`
- 新增 `ErrorChain` 接口（如上）。
- `AddErrorTrace`：返回类型 `*Error` → `ErrorChain`，保留现有 `if e == nil { return nil }`。
- `SetHttpError`：返回类型 → `ErrorChain`，**补** `if e == nil { return nil }`（原本 nil receiver 会 panic）。
- `WithContinueError`：返回类型 → `ErrorChain`，**补** nil 保护。
- `MakeError` / `MakeKafkaError` / `TranslateError` / `UnMarshalError` / `WhetherInterrupt`：**不动**。
  - 已验证 `WhetherInterrupt` 对 typed nil 已安全（`errors.AsType[*Error]` 命中 nil 指针 → `e == nil` → 返回 false），误判只发生在裸 `err != nil` 处。
- 内部链 `MakeError(..).SetHttpError(..).AddErrorTrace(..)`（error.go:52-54、59-61）无需改，自动兼容。

### 2. `error/error_test.go`
- `newBenchError()` 返回类型 `*Error` → `ErrorChain`（第 30 行）。
- `BenchmarkMarshal_Trace10` 中 `rawErr` 改为 `var rawErr ErrorChain = MakeError(...)`（第 109-111 行，否则 `rawErr = rawErr.AddErrorTrace(...)` 编译不过）。
- `TestTranslateError`（第 16-25 行）**现在就是失败的**（已实跑确认：`error_test.go:23: fail`），改后自然通过，正好作为回归测试。

### 3. `error/README.md`
- 补充规则：
  - `TranslateError` / `MakeError` 返回值**必须继续链式调用**，禁止直接 `var err error = TranslateError(raw)`（仍是 typed nil 陷阱）；
  - nil 之后不要再继续链（见风险节）。

### 4. `error/db_error.go`、`log/log.go`
- 无需改动（`IsMysqlError` 等返回 `error`，`MakeError(..).SetHttpError(..)` 产出的 `ErrorChain` 可直接转换；`log` 包不接触 `*Error`）。以编译验证为准。

## 四、验证步骤

1. `go build ./...`
2. `go vet ./...`
3. `go test ./error/ -run TestTranslateError -v` → 预期 PASS（当前 FAIL）
4. `go test ./error/ -run '^$' -bench . -benchmem` → 与基线对比（指针装箱接口不增加堆分配，预期 allocs 不变、耗时 +1~2ns）：

```
BenchmarkMarshal-20              194.1 ns/op   379 B/op   4 allocs/op
BenchmarkUnmarshal-20            351.4 ns/op   441 B/op   4 allocs/op
BenchmarkMarshalUnmarshal-20     723.1 ns/op   888 B/op   8 allocs/op
BenchmarkMarshal_Trace1-         235.2 ns/op   311 B/op   4 allocs/op
BenchmarkMarshal_Trace4-         358.9 ns/op   381 B/op   4 allocs/op
BenchmarkMarshal_Trace10-        476.2 ns/op   519 B/op   4 allocs/op
```

## 五、取舍与残留风险

1. **nil 之后不能再链**：`TranslateError(nil).AddErrorTrace("a").AddErrorTrace("b")` 第二跳会在 nil 接口上调方法而 panic（现状是静默透传）。这是「赋值 nil 安全」与「nil 后可继续链」的根本二选一，无法兼得。
   - 实际影响极小：`SetHttpError`/`WithContinueError` 现状下 nil receiver 本就 panic；唯一新增的回退点是「连续两个 AddErrorTrace 且第一跳为 nil」，仅在基准代码出现。文档约定「单跳即终态」即可。
2. **残留陷阱**：`var err error = TranslateError(raw)`（不接链式调用）仍是 typed nil。用 README 约束，后续可加 lint。
3. **兼容性**：外部若有 `var e *newerror.Error = MakeError(..).SetHttpError(..)` 之类写法会编译不过，需改为 `ErrorChain` 或 `TranslateError` 取值（本仓库内无此用法，已全量 grep 确认）。

## 六、备选方案（若允许改调用点，可作为更保守的选择）

```go
// 包一层，零签名变更、零链式回退
func Trace(err error, trace string) error {
	if err == nil {
		return nil
	}
	return TranslateError(err).AddErrorTrace(trace)
}
// 调用点：err = newerror.Trace(err, "-")
```

或在 defer 内判 nil：
```go
defer func(trace string) {
	if err != nil {
		err = TranslateError(err).AddErrorTrace(trace)
	}
}("-")
```
两者都改变了调用写法，与本次「不改调用方法」的诉求冲突，仅列为备选。

## 七、方案评审（用户已调整并实施，2026-11-16）

**用户实际做法**：不区分「起点/续点」，把 `MakeError`、`MakeKafkaError`、`WithContinueError`、`SetHttpError`、`AddErrorTrace`、`IsContextError` 的返回类型统一改为未导出接口 `myError`；`TranslateError` 保持返回 `*Error`；error.go:113 补了 `.(*Error)` 断言；测试同步更新。

**验证结果（已实跑）**：
- `go build ./...` / `go vet ./...` 通过
- `TestTranslateError` 由 FAIL → **PASS**（核心 bug 已修复：`TranslateError(nil).AddErrorTrace(t)` 赋值给 `error` 得到真正的 nil）
- 全仓 grep 确认无其他调用点受影响（`log` 包只用 `ErrorStatue`，`commondao` 不用 error 包）
- 基准 allocs 与基线完全一致（Marshal 4 / Unmarshal 4 / 组合 8）

**判定：核心问题已解决，可以用。** 剩余 5 个收尾项（见下）。

### 剩余工作

1. **导出接口名**：`myError` 未导出，但被 `MakeError` 等导出函数返回——外部包无法声明该类型的变量（只能用 `:=` 或直接赋给 `error`），linter（revive/golint）会报 "exported func returns unexported type"。建议改名导出，如 `ErrorChain`。涉及 error.go、error_test.go、README。
2. **补 nil 保护**：`SetHttpError` / `WithContinueError` 仍无 `if e == nil { return nil }`，`TranslateError(nil).SetHttpError(...)`、`TranslateError(nil).WithContinueError()` 会 panic（nil receiver 写字段）。与已 nil 安全的 `AddErrorTrace`/`MarshalError` 不一致，建议补齐。
3. **README 未同步**，需补充三条硬规则：
   - `TranslateError` 的返回值**必须继续链式调用**（`AddErrorTrace`/`SetHttpError`/`MarshalError`/`WithContinueError`），禁止直接 `var err error = TranslateError(raw)`——这仍是 typed nil 陷阱（`TranslateError` 必须保持返回具体类型，否则 `TranslateError(nil).AddErrorTrace(t)` 会在 nil 接口上调方法直接 panic，这是无解的二选一）；
   - nil 之后不可再链（`TranslateError(nil).AddErrorTrace(a).AddErrorTrace(b)` 第二跳 panic）；
   - `MakeError` 等返回值已是接口类型，外部不要写 `var e *newerror.Error = MakeError(...)`。
4. **error.go:113 断言脆弱**：`...AddErrorTrace("error:TranslateError").(*Error)` 依赖该链必然非 nil，后续若改动易踩雷，建议改为先赋值再断言或加注释约束。
5. **性能复测**：本轮基准看似变慢（Marshal 194→232、Unmarshal 351→450、组合 723→966 ns），但对照组 `BenchmarkNativeErrorsNew`（完全不受本次改动影响）同样从 13.67→23.06 ns（+69%），且 allocs 全程一致——判定为机器状态（散热/降频）导致的测量噪声，非代码回退。合并前建议 `git stash` 前后各跑一轮用 benchstat A/B 确认。

### 附带发现（与本次无关，未处理）

- `gofmt -l` 报 `log/debug_log.go` 格式问题（改动前就存在，git status 显示该文件未被修改）。
