# NewLog
## 说明
基于zap包封装的日志包
## 用途
模块化记录日志
## 使用方法
### 初始化
调用InitLog，传入service和equipID，这样整个微服务实例的日志全部携带service和equipID，便于在排查问题的时候得知具体实例的信息
### 基础用法
**注意，每个方法都会返回新的实例，需要接收**

| 方法签名                                          | 是否必须调用   | 用法                                                  |
|---------------------------------------------------|----------------|-------------------------------------------------------|
| AddLatencyAndTime(beginTime time.Time) Logger     | 否             | 传入开始时间，记录过程中的时长                        |
| AddTraceID(traceID string) Logger                 | 否（建议加上） | 记录链路追踪时的请求id                                |
| AddError[t ~int]\(err error, statueCode t) Logger | 发生错误时调用 | 记录错误以及错误码，错误码基于int均可，支持newerror包 |
| AddHttpCode(httpStatue int) Logger                | 否             | 记录http状态码                                        |
| AddOperation(operation string) Logger             | 是             | 记录该操作，为日志中msg字段                           |
| AddUserID(userID int64) Logger                    | 否             | 记录进行访问的用户的id                                |
| AddIp(ip string) Logger                           | 否             | 记录访问者的ip信息                                    |
| AddLevel[t ~int8]\(level t) Logger                | 是             | 记录日志等级，建议直接使用newerror包的Level           |

最后调用`.Log()`输出日志信息

### gateway
这一部分是封装好的，用于web应用网关层的模板，可能有一点和当前版本不兼容
#### 日志middleware
使用模板
```go
func Log(rawLogger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		beginTime := time.Now()
		trace := uuid.NewString()
		logger := newlog.AddTraceID(rawLogger, trace)
		c.Set("logger", logger)
		c.Set("trace", trace)

		c.Next()

		message := c.GetString("log_message")
		loglevel := c.GetInt("log_level")
		RawLogger, exist := c.Get("logger")
		if !exist {
			newlog.Log(rawLogger, newerror.LevelFatal, "Middleware Can't Get Logger")
		}
		logger, ok := RawLogger.(*zap.Logger)
		if !ok {
			newlog.Log(rawLogger, newerror.LevelFatal, "Middleware Can't Get Logger")
		}
		logger = newlog.AddLatencyAndTime(logger, beginTime)
		newlog.Log(logger, zapcore.Level(loglevel), message)
	}
}

```
#### handler
使用模板
```text
    a, _ := c.Get("logger")
	logger := a.(*zap.Logger)
	defer c.Set("logger",logger)
	……
	if err!=nil{
	    ……
	    logger=logger.AddHttpCode(HttpCode).
            AddLevel(LogLevel).
            AddError(err,StatusCode)
		return
	}
	……
	logger=logger.AddHttpCode(StatusOK).
        AddLevel(LogLevel)
	return
```
### 微服务Handler
```text
    logger:=rawLogger.AddTraceID(TraceID)
    ……
    if err!=nil{
        logger = logger.AddError(err, StatusCode).
            AddOperation(operation).
            AddLevel(LogLevel).
            Log()
		return nil, err
    }
    logger =AddOperation(operation).
         AddLevel(LogLevel).
         Log()
	return resp, nil
```