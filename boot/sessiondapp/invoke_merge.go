package sessiondapp

func mergeInvokeHandlers(groups ...map[string]InvokeHandler) map[string]InvokeHandler {
	out := make(map[string]InvokeHandler)
	for _, group := range groups {
		for method, handler := range group {
			if handler != nil {
				out[method] = handler
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
