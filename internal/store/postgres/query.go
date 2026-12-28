// Package postgres implements the storage contracts on PostgreSQL.
package postgres

import (
	"context"
	stderrors "errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-go-kit/pkg/errors"
	"github.com/webitel/webitel-go-kit/pkg/sqlkit/order"

	"github.com/webitel/webitel-ai-hub/internal/store"
	"github.com/webitel/webitel-ai-hub/internal/store/query"
)

// querier is a pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// getOne returns the single row of a query, or notFound when there is none.
func getOne[T any](ctx context.Context, db querier, notFound error, sql string, args pgx.NamedArgs) (*T, error) {
	rows, err := db.Query(ctx, sql, args)
	if err != nil {
		return nil, err
	}

	item, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByNameLax[T])
	if stderrors.Is(err, pgx.ErrNoRows) {
		return nil, notFound
	}

	return item, err
}

func getAll[T any](ctx context.Context, db querier, sql string, args pgx.NamedArgs) ([]*T, error) {
	rows, err := db.Query(ctx, sql, args)
	if err != nil {
		return nil, err
	}

	return pgx.CollectRows(rows, pgx.RowToAddrOfStructByNameLax[T])
}

// getPage adds the order and the page to a list query and reports whether a
// further page exists.
func getPage[T any](
	ctx context.Context, db querier, sorter *order.Sorter, page store.Page, sql string, args pgx.NamedArgs,
) ([]*T, bool, error) {
	orderBy, err := sorter.SQL(strings.Split(page.Sort, ","))
	if err != nil {
		return nil, false, sortError(err)
	}

	args["limit"] = query.PageLimit(page.Size)
	args["offset"] = (page.Number - 1) * page.Size

	items, err := getAll[T](ctx, db, sql+" ORDER BY "+orderBy+", t.id LIMIT @limit OFFSET @offset", args)
	if err != nil {
		return nil, false, err
	}

	items, next := query.ResolvePaging(page.Size, items)

	return items, next, nil
}

func sortError(err error) error {
	message := "sort is invalid"

	var orderErr *order.Error
	if stderrors.As(err, &orderErr) {
		message += ": " + strings.TrimPrefix(orderErr.Error(), "order: ")
	}

	return errors.InvalidArgument(message, errors.WithID("ai_hub.list.sort_invalid"), errors.WithCause(err))
}

// namePattern turns a search string into an ILIKE pattern. "*" matches any
// characters; without it the string is searched for anywhere in the name.
func namePattern(search string) *string {
	if search == "" {
		return nil
	}

	pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `*`, `%`).Replace(search)
	if !strings.Contains(search, "*") {
		pattern = "%" + pattern + "%"
	}

	return &pattern
}

// nullable turns an empty filter into NULL, which the list queries skip.
func nullable(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}
