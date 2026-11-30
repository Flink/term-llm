package moneytimeline

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Record recovery is owned by startup and the atomic ledger writer. Timeline
// reads use one read-only snapshot for coverage, both windows, and invalidation.
func Read(ctx context.Context, db *sql.DB, chart Response, group string, scope Scope) (Response, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Response{}, err
	}
	defer tx.Rollback()
	var earliest sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT min(started) FROM money_history`).Scan(&earliest); err != nil {
		return Response{}, err
	}
	if earliest.Valid {
		chart.HistoryStart = new(time.UnixMilli(earliest.Int64).In(chart.Start.Location()))
	}
	budget := maxRawRows
	windows := make([]readWindow, len(chart.Buckets))
	for i, b := range chart.Buckets {
		through := b.End.Add(-time.Nanosecond).UnixMilli()
		if i == len(chart.Buckets)-1 && !chart.exclusiveEnd {
			through = b.End.UnixMilli()
		}
		windows[i] = planWindow(bounds{ceilMillis(b.Start), through})
		if err := windows[i].preflight(ctx, tx, &budget); err != nil {
			return Response{}, fmt.Errorf("plan current timeline: %w", err)
		}
	}
	start, end := chart.PreviousWindow()
	hasPrevious := earliest.Valid && earliest.Int64 <= start.UnixMilli() && end.After(start)
	var previous readWindow
	if hasPrevious {
		previous = planWindow(bounds{ceilMillis(start), end.Add(-time.Nanosecond).UnixMilli()})
		if err := previous.preflight(ctx, tx, &budget); err != nil {
			return Response{}, fmt.Errorf("plan previous timeline: %w", err)
		}
	}

	r := reader{tx: tx, scope: scope}
	aggs := make([]map[string]*Aggregate, len(chart.Buckets))
	currencies := map[string]bool{}
	for i, w := range windows {
		if aggs[i], err = r.window(ctx, w, group, currencies); err != nil {
			return Response{}, fmt.Errorf("read current timeline: %w", err)
		}
	}
	chart.Currencies = SortedCurrencies(currencies)
	for i := range chart.Buckets {
		chart.Buckets[i].Series = BucketSeries(aggs[i], chart.Currencies)
	}
	if hasPrevious {
		previousCurrencies := map[string]bool{}
		prev, err := r.window(ctx, previous, "total", previousCurrencies)
		if err != nil {
			return Response{}, fmt.Errorf("read previous timeline: %w", err)
		}
		a := prev["total"]
		if a == nil {
			a = NewAggregate("Total")
		}
		chart.Previous = new(SeriesFromAggregate("total", a, SortedCurrencies(previousCurrencies)))
	}
	return chart, nil
}

func ceilMillis(t time.Time) int64 {
	return t.Add(time.Millisecond - time.Nanosecond).UnixMilli()
}

// ErrWarming avoids doing a range-sized scan of raw historical JSON during a
// cold migration. The budget includes both current and previous windows.
var ErrWarming = errors.New("timeline rollups are warming")

const maxRawRows = 160_000

type readWindow struct {
	first, last int64 // entire slots, excluding any partial edges
	edges       [2]bounds
	nEdges      int
	dirty       bool
}

func planWindow(b bounds) readWindow {
	if b.from > b.through {
		return readWindow{first: 1, last: 0}
	}
	w := readWindow{first: slotFor(b.from), last: slotFor(b.through)}
	if sb := slotBounds(w.first); b.from > sb.from {
		w.edges[w.nEdges] = bounds{b.from, min(sb.through, b.through)}
		w.nEdges++
		w.first++
	}
	if w.first <= w.last {
		if sb := slotBounds(w.last); b.through < sb.through {
			w.edges[w.nEdges] = bounds{sb.from, b.through}
			w.nEdges++
			w.last--
		}
	}
	return w
}

const edgeRawFrom = ` FROM money_history INDEXED BY money_history_started WHERE started BETWEEN ? AND ?`

// The dirty primary key drives the loop; each raw seek uses the same started index.
const dirtyRawFrom = ` FROM money_rollup_dirty d CROSS JOIN money_history m INDEXED BY money_history_started
 WHERE d.slot BETWEEN ? AND ? AND m.started BETWEEN
 CASE WHEN d.slot<=0 THEN (d.slot-1)*900000+1 ELSE d.slot*900000 END AND
 CASE WHEN d.slot<0 THEN d.slot*900000 ELSE (d.slot+1)*900000-1 END`

const countRaw = `SELECT count(*) FROM (SELECT 1`
const limitRaw = ` LIMIT ?)`

func (w *readWindow) preflight(ctx context.Context, tx *sql.Tx, remaining *int) error {
	count := func(query string, from, to int64) error {
		var n int
		if err := tx.QueryRowContext(ctx, query, from, to, *remaining+1).Scan(&n); err != nil {
			return err
		}
		*remaining -= n
		if *remaining < 0 {
			return ErrWarming
		}
		return nil
	}
	for _, edge := range w.edges[:w.nEdges] {
		if err := count(countRaw+edgeRawFrom+limitRaw, edge.from, edge.through); err != nil {
			return err
		}
	}
	if w.first > w.last {
		return nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM money_rollup_dirty WHERE slot BETWEEN ? AND ?)`, w.first, w.last).Scan(&w.dirty); err != nil {
		return err
	}
	if w.dirty {
		return count(countRaw+dirtyRawFrom+limitRaw, w.first, w.last)
	}
	return nil
}

type reader struct {
	tx    *sql.Tx
	scope Scope
}

func (r *reader) window(ctx context.Context, w readWindow, group string, currencies map[string]bool) (map[string]*Aggregate, error) {
	out := map[string]*Aggregate{}
	visit := func(row rawRow) error {
		if !row.matches(r.scope) {
			return nil
		}
		key, label := GroupIdentity(row.rec, row.caller, row.route, group)
		a := groupAggregate(out, key)
		a.setLabel(label, firstRow{row.ms, row.id})
		AccumulateRecord(a, row.rec, currencies)
		return nil
	}
	for _, edge := range w.edges[:w.nEdges] {
		if err := rawRows(ctx, r.tx, edge, visit); err != nil {
			return nil, err
		}
	}
	if w.first > w.last {
		return out, nil
	}
	if err := r.clean(ctx, w.first, w.last, group, out, currencies, w.dirty); err != nil {
		return nil, err
	}
	if w.dirty {
		rows, err := r.tx.QueryContext(ctx, `SELECT m.started,m.request_id,m.caller,m.route,m.data`+dirtyRawFrom, w.first, w.last)
		if err != nil {
			return nil, err
		}
		if err := consumeRaw(rows, visit); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func groupAggregate(groups map[string]*Aggregate, key string) *Aggregate {
	if a := groups[key]; a != nil {
		return a
	}
	a := NewAggregate("")
	groups[key] = a
	return a
}

const rollupMetrics = `cost,cost_count,estimated,plan_cost,plan_count,plan_known,tokens,input,output,cache_read,cache_write,token_known,unknown_cost,unknown_tokens,plan`

// SQLite total() uses compensated summation and is exact for our nonnegative
// integer sums representable in JSON (<= 2^53-1). Casting larger sums saturates
// at MaxInt64; the merge rejects anything above the JSON limit. SUM(integer)
// would abort the entire request if any group reached SQLite's int64 limit.
const groupedMetrics = `sum(cost),sum(cost_count),max(estimated),sum(plan_cost),sum(plan_count),max(plan_known),
 sum(tokens),sum(input),sum(output),sum(cache_read),sum(cache_write),sum(token_known),sum(unknown_cost),sum(unknown_tokens),sum(plan)`

var widenMoneySums = strings.NewReplacer(
	"sum(cost)", "CAST(total(cost) AS INTEGER)", "sum(plan_cost)", "CAST(total(plan_cost) AS INTEGER)",
	"sum(tokens)", "CAST(total(tokens) AS INTEGER)", "sum(input)", "CAST(total(input) AS INTEGER)",
	"sum(output)", "CAST(total(output) AS INTEGER)", "sum(cache_read)", "CAST(total(cache_read) AS INTEGER)",
	"sum(cache_write)", "CAST(total(cache_write) AS INTEGER)",
)

func (r *reader) clean(ctx context.Context, first, last int64, group string, out map[string]*Aggregate, currencies map[string]bool, dirty bool) error {
	projection := 0
	if group == "total" && len(r.scope) == 0 {
		projection = 1
	}
	args := []any{projection, first, last}
	var filters strings.Builder
	for _, dimension := range []string{"client", "provider", "model"} {
		if value, ok := r.scope[dimension]; ok {
			filters.WriteString(" AND " + dimension + "=?")
			args = append(args, value)
		}
	}
	from := ` FROM money_rollup m WHERE projection=? AND slot BETWEEN ? AND ?` + filters.String()
	if dirty {
		from += ` AND NOT EXISTS (SELECT 1 FROM money_rollup_dirty d WHERE d.slot=m.slot)`
	}
	var query string
	switch group {
	case "client":
		query = `SELECT client,currency,first_ms,first_id,label,` + rollupMetrics + from
	case "model", "provider":
		query = `SELECT ` + group + `,currency,0,'','',` + groupedMetrics + from + ` GROUP BY ` + group + `,currency`
	default:
		query = `SELECT 'total',currency,0,'','',` + groupedMetrics + from + ` GROUP BY currency`
	}
	merge := func(u rollupRow) {
		a := groupAggregate(out, u.key)
		if group == "client" {
			a.setLabel(u.label, u.first)
		} else {
			a.Label = staticLabel(group, u.key)
		}
		u.merge(a, currencies)
	}
	if group == "client" {
		return r.scanRollup(ctx, query, args, merge)
	}
	rows, err := r.queryRollup(ctx, query, args)
	if err != nil {
		return err
	}
	for _, u := range rows {
		merge(u)
	}
	return nil
}

// Exact integer SUM is the fast path. For outliers, run the same indexed
// aggregation with saturated sums, not a scan of raw evidence.
func (r *reader) queryRollup(ctx context.Context, query string, args []any) ([]rollupRow, error) {
	var out []rollupRow
	collect := func(u rollupRow) { out = append(out, u) }
	err := r.scanRollup(ctx, query, args, collect)
	if err != nil && strings.Contains(err.Error(), "integer overflow") {
		out = out[:0]
		err = r.scanRollup(ctx, widenMoneySums.Replace(query), args, collect)
	}
	return out, err
}

func (r *reader) scanRollup(ctx context.Context, query string, args []any, visit func(rollupRow)) error {
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u rollupRow
		if err := u.scan(rows); err != nil {
			return err
		}
		visit(u)
	}
	return rows.Err()
}

func staticLabel(group, key string) string {
	switch group {
	case "provider":
		return cmp.Or(strings.TrimSpace(key), "Unknown provider")
	case "model":
		return cmp.Or(strings.TrimPrefix(key, "model:"), "Unknown model")
	default:
		return "Total"
	}
}

type rollupRow struct {
	key, currency, label                                       string
	first                                                      firstRow
	cost, costCount, estimated, planCost, planCount, planKnown int64
	tokens, tokenCount, unknownCost, unknownTokens, plan       int64
	parts                                                      TokenParts
}

func (u *rollupRow) scan(rows *sql.Rows) error {
	return rows.Scan(&u.key, &u.currency, &u.first.ms, &u.first.id, &u.label, &u.cost, &u.costCount, &u.estimated, &u.planCost, &u.planCount, &u.planKnown,
		&u.tokens, &u.parts.Input, &u.parts.Output, &u.parts.CacheRead, &u.parts.CacheWrite, &u.tokenCount, &u.unknownCost, &u.unknownTokens, &u.plan)
}

func (u rollupRow) merge(a *Aggregate, currencies map[string]bool) {
	c := u.currency
	a.UnknownCost += u.unknownCost
	a.UnknownTokens += u.unknownTokens
	a.Plan += u.plan
	if u.tokens > maxMoneyMicros-a.Tokens {
		a.UnknownTokens += u.tokenCount
	} else if u.tokenCount > 0 {
		a.TokenKnown = true
		a.tokenCount += u.tokenCount
		a.Tokens += u.tokens
		a.TokenParts.Input += u.parts.Input
		a.TokenParts.Output += u.parts.Output
		a.TokenParts.CacheRead += u.parts.CacheRead
		a.TokenParts.CacheWrite += u.parts.CacheWrite
	}
	if c == "" {
		return
	}
	if u.cost > maxMoneyMicros-a.Cost[c] {
		a.UnknownCost += u.costCount
		a.Estimated[c] = true
	} else if u.costCount > 0 {
		a.Cost[c] += u.cost
		a.Estimated[c] = a.Estimated[c] || u.estimated != 0
		currencies[c] = true
		a.costCount[c] += u.costCount
	}
	p := a.planCost[c]
	if u.planCost > maxMoneyMicros-p.micros {
		a.UnknownCost += u.planCount
	} else if u.planKnown != 0 {
		if a.planCost == nil {
			a.planCost = map[string]timelinePlanCost{}
		}
		a.planCost[c] = timelinePlanCost{micros: p.micros + u.planCost, complete: p.complete + u.planCount}
		currencies[c] = true
	}
}
