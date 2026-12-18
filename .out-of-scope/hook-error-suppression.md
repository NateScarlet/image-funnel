# 钩子失败的错误上报不做抑制

不为钩子执行失败做错误抑制：服务端的钩子错误、前端的失败 rejection 都照常记录并上报，不因为「用户已经看到可读提示」而吞掉或降噪。

## Why this is out of scope

钩子的执行体是用户可编辑的外部脚本。应用侧看到的往往只是 `hook script failed`，而脚本自身的 bug、环境差异、依赖缺失只能靠 stderr、退出码和调用链定位。若在把文案展示给用户之后就移除记录，错误监控里只剩成功路径，钩子的问题只能靠用户复述。

具体到 #231：Apollo error link 确实已经把脚本 stderr 的友好文案展示给用户，但 `dispatch` 返回的 Promise rejection 同时携带着「哪个钩子、哪次调用、什么栈」的定位信息。移除它会让同一失败少一条可检索的记录，因此不处理。

这不代表重复上报是合理的：降噪应当在保留一次有意义记录的前提下做（同一失败只报一次、补齐上下文），而不是把记录整体吞掉。

## Prior requests

- #231 — "CombinedGraphQLErrors: 钩子失败已展示给用户后又产生未处理的 Promise rejection"（维护者标记 `wontfix`）
