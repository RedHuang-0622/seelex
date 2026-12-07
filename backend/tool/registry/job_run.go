package registry

// job_run.go — 作业契约的执行侧说明。
//
// bg_manage 的所有管理动作（observe / fetch / kill / done）均为严格非阻塞瞬时操作，
// 已移除同步阻塞等待（awaitAsyncDeadline / clampAsyncWaitMS）。长任务生命周期由
// 后台 board context 超时与 bg_manage(op=kill) 管控，并在终态经 job.finished 自动回填。
