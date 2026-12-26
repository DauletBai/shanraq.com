package admin

import (
	"strconv"

	"shanraq.com/jethttp/web"
)

const reportLimit = 20

// Keep exact PostgreSQL totals as text through JSON and the browser.
// A missing sum is distinct from zero, even for a nonempty group.
type reportRow struct {
	Group   *string `json:"group"`
	Records string  `json:"records"`
	Values  string  `json:"values"`
	Sum     *string `json:"sum"`
}

type reportResult struct {
	Total     reportRow   `json:"total"`
	Groups    []reportRow `json:"groups"`
	Truncated bool        `json:"truncated"`
}

func (p *Panel) reportQuery(raw string) (string, []any, bool) {
	q, ok := parseFilters(raw, "group", "sum")
	if !ok {
		return "", nil, false
	}
	from, args, ok := p.selection(q, nil)
	if !ok {
		return "", nil, false
	}
	var bucket, amount string
	order := "count(*) DESC, bucket ASC NULLS LAST"
	for _, f := range p.fields {
		col := `"` + f.Name + `"`
		if f.Name == q.Get("group") {
			switch f.Kind {
			case "enum", "bool":
				bucket = col + "::text"
			case "datetime", "date":
				if f.Kind == "datetime" {
					col += " AT TIME ZONE 'UTC'"
				}
				bucket = "to_char(" + col + ", 'YYYY-MM')"
				order = "bucket DESC NULLS LAST"
			}
		}
		if f.Name == q.Get("sum") {
			switch f.Kind {
			case "money", "decimal", "int64":
				amount = col
			}
		}
	}
	if q.Get("group") != "" && bucket == "" || q.Get("sum") != "" && amount == "" {
		return "", nil, false
	}
	if amount == "" {
		amount = "NULL::numeric"
	}
	// One statement gives the grand total and breakdown the same snapshot.
	// GROUPING distinguishes a NULL field from the overall total.
	const counts = "count(*)::text, count(amount)::text, sum(amount)::text"
	if bucket == "" {
		return "SELECT 1, NULL::text, " + counts + " FROM (SELECT " + amount + " AS amount" + from + ") AS selected", args, true
	}
	return "SELECT GROUPING(bucket), bucket, " + counts +
		" FROM (SELECT " + bucket + " AS bucket, " + amount + " AS amount" + from + ") AS selected" +
		" GROUP BY GROUPING SETS ((), (bucket)) ORDER BY GROUPING(bucket) DESC, " + order +
		" LIMIT " + strconv.Itoa(reportLimit+2), args, true
}

func (p *Panel) report(w *web.Response, r *web.Request) {
	query, args, ok := p.reportQuery(r.URL.RawQuery)
	if !ok {
		web.Error(w, "Check report fields and filters", 400)
		return
	}
	rows, err := p.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	result := reportResult{Groups: []reportRow{}}
	for rows.Next() {
		var total int
		var row reportRow
		if err := rows.Scan(&total, &row.Group, &row.Records, &row.Values, &row.Sum); err != nil {
			failure(w)
			return
		}
		switch {
		case total == 1:
			result.Total = row
		case len(result.Groups) == reportLimit:
			result.Truncated = true
		default:
			result.Groups = append(result.Groups, row)
		}
	}
	if rows.Err() != nil || result.Total.Records == "" {
		failure(w)
		return
	}
	web.JSON(w, 200, result)
}
