package workunit

import "errors"

// ErrNestedSubagentForbidden 是嵌套派生子代理的统一拒绝哨兵（工具面与进程深度闸共用）。
var ErrNestedSubagentForbidden = errors.New("workunit: nested subagent dispatch is forbidden")
