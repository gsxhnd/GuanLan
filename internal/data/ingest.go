package data

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// QualityIssueRow is a single data_quality_issues insert.
type QualityIssueRow struct {
	IssueID     string
	StockCode   string
	TradeDate   *time.Time
	IssueType   string
	Severity    string
	Message     string
	DataVersion string
	CreatedAt   time.Time
}

// IngestDailyBarsResult summarizes a stock ingest.
type IngestDailyBarsResult struct {
	StockCode    string
	BarsWritten  int
	DataVersion  string
	Completeness float64
}

// IngestDailyBars writes cleaned bars (+ optional quality issues) and marks stock ready.
func (s *Store) IngestDailyBars(
	ctx context.Context,
	stockCode string,
	market Market,
	stockName string,
	bars []DailyBar,
	issues []QualityIssueRow,
	completeness float64,
	dataVersion string,
) (IngestDailyBarsResult, error) {
	stockCode = strings.ToUpper(strings.TrimSpace(stockCode))
	if stockCode == "" {
		return IngestDailyBarsResult{}, fmt.Errorf("stock_code is required")
	}
	if dataVersion == "" {
		dataVersion = fmt.Sprintf("v%s", time.Now().UTC().Format("20060102T150405"))
	}
	if market == "" {
		entry, err := ParsePoolSymbol(stockCode, "")
		if err == nil {
			market = entry.Market
		} else {
			market = MarketUS
		}
	}
	if stockName == "" {
		stockName = stockCode
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return IngestDailyBarsResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()
	_, _ = tx.ExecContext(ctx, `
		INSERT INTO data_versions (version_id, description, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT (version_id) DO NOTHING
	`, dataVersion, fmt.Sprintf("ingest %s", stockCode), now)

	var startDate, endDate *time.Time
	for _, bar := range bars {
		bar.StockCode = stockCode
		if bar.Market == "" {
			bar.Market = market
		}
		bar.DataVersion = dataVersion
		if bar.Source == "" {
			bar.Source = "yfinance"
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO daily_bars (
				stock_code, market, trade_date, open, high, low, close, volume,
				amount, adj_factor, source, data_version
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (stock_code, trade_date) DO UPDATE SET
				market = excluded.market,
				open = excluded.open,
				high = excluded.high,
				low = excluded.low,
				close = excluded.close,
				volume = excluded.volume,
				amount = excluded.amount,
				adj_factor = excluded.adj_factor,
				source = excluded.source,
				data_version = excluded.data_version
		`, bar.StockCode, bar.Market, bar.TradeDate, bar.Open, bar.High, bar.Low, bar.Close,
			bar.Volume, bar.Amount, bar.AdjFactor, bar.Source, bar.DataVersion)
		if err != nil {
			return IngestDailyBarsResult{}, fmt.Errorf("ingest bar: %w", err)
		}
		d := bar.TradeDate
		if startDate == nil || d.Before(*startDate) {
			startDate = &d
		}
		if endDate == nil || d.After(*endDate) {
			endDate = &d
		}

		_, _ = tx.ExecContext(ctx, `
			INSERT INTO daily_bars_raw (
				stock_code, market, trade_date, open, high, low, close, volume,
				amount, source, ingested_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (stock_code, trade_date, source) DO UPDATE SET
				open = excluded.open,
				high = excluded.high,
				low = excluded.low,
				close = excluded.close,
				volume = excluded.volume,
				amount = excluded.amount,
				ingested_at = excluded.ingested_at
		`, bar.StockCode, bar.Market, bar.TradeDate, bar.Open, bar.High, bar.Low, bar.Close,
			bar.Volume, bar.Amount, bar.Source, now)
	}

	for _, issue := range issues {
		if issue.IssueID == "" {
			issue.IssueID = uuid.NewString()
		}
		if issue.CreatedAt.IsZero() {
			issue.CreatedAt = now
		}
		if issue.DataVersion == "" {
			issue.DataVersion = dataVersion
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO data_quality_issues (
				issue_id, stock_code, trade_date, issue_type, severity, message, data_version, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, issue.IssueID, issue.StockCode, issue.TradeDate, issue.IssueType, issue.Severity,
			issue.Message, issue.DataVersion, issue.CreatedAt)
		if err != nil {
			return IngestDailyBarsResult{}, fmt.Errorf("ingest quality issue: %w", err)
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO stock_data_status (
			stock_code, stock_name, market, training_index_code,
			data_start_date, data_end_date, completeness, missing_ranges,
			last_update, sync_status
		) VALUES (?, ?, ?, NULL, ?, ?, ?, NULL, ?, ?)
		ON CONFLICT (stock_code) DO UPDATE SET
			stock_name = excluded.stock_name,
			market = excluded.market,
			data_start_date = COALESCE(excluded.data_start_date, stock_data_status.data_start_date),
			data_end_date = COALESCE(excluded.data_end_date, stock_data_status.data_end_date),
			completeness = excluded.completeness,
			last_update = excluded.last_update,
			sync_status = excluded.sync_status
	`, stockCode, stockName, market, startDate, endDate, completeness, now, StockStatusReady)
	if err != nil {
		return IngestDailyBarsResult{}, fmt.Errorf("upsert stock status: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return IngestDailyBarsResult{}, err
	}
	return IngestDailyBarsResult{
		StockCode:    stockCode,
		BarsWritten:  len(bars),
		DataVersion:  dataVersion,
		Completeness: completeness,
	}, nil
}

// MarkStockSyncFailed sets stock_data_status to missing after a failed sync.
func (s *Store) MarkStockSyncFailed(ctx context.Context, stockCode string) error {
	return s.UpsertStockDataStatus(ctx, StockDataStatus{
		StockCode:  stockCode,
		StockName:  stockCode,
		Market:     inferMarketFromCode(stockCode),
		SyncStatus: StockStatusMissing,
	})
}

func inferMarketFromCode(code string) Market {
	entry, err := ParsePoolSymbol(code, "")
	if err != nil {
		return MarketUS
	}
	return entry.Market
}

// IngestCorporateActions upserts market-data dividends/splits. Empty slice is a no-op.
func (s *Store) IngestCorporateActions(
	ctx context.Context,
	stockCode string,
	market Market,
	actions []CorporateAction,
	dataVersion string,
) error {
	if len(actions) == 0 {
		return nil
	}
	stockCode = strings.ToUpper(strings.TrimSpace(stockCode))
	if stockCode == "" {
		return fmt.Errorf("stock_code is required")
	}
	if dataVersion == "" {
		dataVersion = fmt.Sprintf("v%s", time.Now().UTC().Format("20060102T150405"))
	}
	if market == "" {
		market = inferMarketFromCode(stockCode)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, action := range actions {
		action.StockCode = stockCode
		if action.Market == "" {
			action.Market = market
		}
		if action.Source == "" {
			action.Source = "yfinance"
		}
		if action.DataVersion == "" {
			action.DataVersion = dataVersion
		}
		if action.ActionType == "" || action.ActionDate.IsZero() {
			continue
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO corporate_actions (
				stock_code, market, action_date, action_type,
				cash_amount, split_ratio, source, data_version
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (stock_code, action_date, action_type, source) DO UPDATE SET
				market = excluded.market,
				cash_amount = excluded.cash_amount,
				split_ratio = excluded.split_ratio,
				data_version = excluded.data_version
		`, action.StockCode, action.Market, action.ActionDate, action.ActionType,
			action.CashAmount, action.SplitRatio, action.Source, action.DataVersion)
		if err != nil {
			return fmt.Errorf("ingest corporate action: %w", err)
		}
	}

	return tx.Commit()
}

// ListCorporateActions returns market-data actions for a stock, newest first.
func (s *Store) ListCorporateActions(ctx context.Context, stockCode string) ([]CorporateAction, error) {
	stockCode = strings.ToUpper(strings.TrimSpace(stockCode))
	rows, err := s.db.QueryContext(ctx, `
		SELECT stock_code, market, action_date, action_type,
		       cash_amount, split_ratio, source, data_version
		FROM corporate_actions
		WHERE stock_code = ?
		ORDER BY action_date DESC, action_type
	`, stockCode)
	if err != nil {
		return nil, fmt.Errorf("list corporate actions: %w", err)
	}
	defer rows.Close()

	var out []CorporateAction
	for rows.Next() {
		var a CorporateAction
		var cash, ratio sql.NullFloat64
		if err := rows.Scan(
			&a.StockCode, &a.Market, &a.ActionDate, &a.ActionType,
			&cash, &ratio, &a.Source, &a.DataVersion,
		); err != nil {
			return nil, fmt.Errorf("scan corporate action: %w", err)
		}
		if cash.Valid {
			a.CashAmount = cash.Float64
		}
		if ratio.Valid {
			a.SplitRatio = ratio.Float64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
