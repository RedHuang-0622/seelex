package memory

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// SearchHandler 返回 memory_search 的 handler（支持传统词法检索与 2-adic 行号区间/分类过滤检索）。
func SearchHandler(port Port) func(context.Context, string) (string, error) {
	return func(ctx context.Context, argsJSON string) (string, error) {
		var input struct {
			Scope      string `json:"scope"`
			Query      string `json:"query"`
			LineFrom   uint64 `json:"line_from"`
			LineTo     uint64 `json:"line_to"`
			Contains   string `json:"contains"`
			Kind       string `json:"kind"`
			SourceKind string `json:"source_kind"`
			Limit      int    `json:"limit"`
		}
		if err := decodeArgs(ToolSearch, argsJSON, &input); err != nil {
			return "", err
		}
		resolvedScope, _, err := ResolveMemoryScope(ctx, input.Scope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}
		state, err := port.Load(ctx, resolvedScope)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}

		useRangeSearch := input.LineFrom > 0 || input.LineTo > 0 ||
			strings.TrimSpace(input.Contains) != "" ||
			strings.TrimSpace(input.Kind) != "" ||
			strings.TrimSpace(input.SourceKind) != ""

		if useRangeSearch {
			limit := input.Limit
			if limit <= 0 {
				limit = storememory.DefaultSearchHits
			}
			if limit > storememory.MaxSearchHits {
				limit = storememory.MaxSearchHits
			}
			contains := strings.TrimSpace(input.Contains)
			if contains == "" {
				contains = strings.TrimSpace(input.Query)
			}
			q := dto.MemoryRangeQuery{
				LineFrom:   input.LineFrom,
				LineTo:     input.LineTo,
				Contains:   contains,
				Kind:       strings.TrimSpace(input.Kind),
				SourceKind: dto.MemorySourceKind(strings.TrimSpace(input.SourceKind)),
				Limit:      limit,
			}
			res, err := storememory.SearchInRangeState(state, q)
			if err != nil {
				return "", fmt.Errorf("%s: %w", ToolSearch, err)
			}
			rows := make([]map[string]interface{}, 0, len(res.Entries))
			for _, entry := range res.Entries {
				rows = append(rows, map[string]interface{}{
					"id":          entry.ID,
					"title":       entry.Title,
					"tags":        entry.Tags,
					"line_from":   entry.LineFrom,
					"line_to":     entry.LineTo,
					"kind":        entry.Kind,
					"source_kind": entry.SourceKind,
					"snippet":     storememory.Snippet(entry.Body, SnippetBytes),
				})
			}
			return encodeResult(map[string]interface{}{
				"scope":   state.Scope,
				"query":   contains,
				"count":   len(rows),
				"entries": len(state.Entries),
				"hits":    rows,
				"stats": map[string]interface{}{
					"blocks_total":    res.Stats.BlocksTotal,
					"blocks_pruned":   res.Stats.BlocksPruned,
					"entries_scanned": res.Stats.EntriesScanned,
				},
			})
		}

		hits, err := storememory.Search(state, input.Query, input.Limit)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ToolSearch, err)
		}
		rows := make([]map[string]interface{}, 0, len(hits))
		for _, hit := range hits {
			rows = append(rows, map[string]interface{}{
				"id":      hit.ID,
				"title":   hit.Title,
				"tags":    hit.Tags,
				"score":   hit.Score,
				"snippet": storememory.Snippet(hit.Body, SnippetBytes),
			})
		}
		return encodeResult(map[string]interface{}{
			"scope":   state.Scope,
			"query":   strings.TrimSpace(input.Query),
			"count":   len(rows),
			"entries": len(state.Entries),
			"hits":    rows,
		})
	}
}
