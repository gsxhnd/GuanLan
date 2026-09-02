package data

import (
	"context"
	"testing"
	"time"
)

func TestStoreMigrateAndDataPageQueries(t *testing.T) {
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	now := time.Date(2026, 6, 23, 0, 0, 0, 0, time.UTC)
	prev := now.AddDate(0, 0, -1)

	if err := store.UpsertStockPoolEntry(ctx, StockPoolEntry{
		YfinanceSymbol: "600519.SS",
		OriginalCode:   "600519",
		Market:         MarketA,
		StockName:      "贵州茅台",
		Exchange:       "SH",
		Currency:       "CNY",
		Source:         PoolSourceCSVImport,
		IsActive:       true,
		SyncDaily:      true,
	}); err != nil {
		t.Fatalf("upsert stock pool: %v", err)
	}

	if err := store.UpsertStockDataStatus(ctx, StockDataStatus{
		StockCode:    "600519.SS",
		StockName:    "贵州茅台",
		Market:       MarketA,
		Completeness: 99.2,
		LastUpdate:   &now,
		SyncStatus:   StockStatusReady,
	}); err != nil {
		t.Fatalf("upsert stock status: %v", err)
	}

	for _, bar := range []DailyBar{
		{StockCode: "600519.SS", Market: MarketA, TradeDate: prev, Open: 1680, High: 1690, Low: 1670, Close: 1688, Volume: 2_000_000, Source: "yfinance", DataVersion: "v1"},
		{StockCode: "600519.SS", Market: MarketA, TradeDate: now, Open: 1688, High: 1712.5, Low: 1675, Close: 1705.2, Volume: 2_840_000, Source: "yfinance", DataVersion: "v1"},
	} {
		if err := store.UpsertDailyBar(ctx, bar); err != nil {
			t.Fatalf("upsert daily bar: %v", err)
		}
	}

	market := MarketA
	stocks, err := store.ListStocks(ctx, ListStocksFilter{Market: &market, Sort: "code"})
	if err != nil {
		t.Fatalf("list stocks: %v", err)
	}
	if len(stocks) != 1 {
		t.Fatalf("expected 1 stock, got %d", len(stocks))
	}
	if stocks[0].StockCode != "600519.SS" {
		t.Fatalf("unexpected stock code: %s", stocks[0].StockCode)
	}
	if stocks[0].Close != 1705.2 {
		t.Fatalf("unexpected close: %v", stocks[0].Close)
	}
	if stocks[0].Change <= 0 {
		t.Fatalf("expected positive change, got %v", stocks[0].Change)
	}

	bars, err := store.ListDailyBars(ctx, ListDailyBarsParams{StockCode: "600519.SS"})
	if err != nil {
		t.Fatalf("list daily bars: %v", err)
	}
	if len(bars) != 2 {
		t.Fatalf("expected 2 bars, got %d", len(bars))
	}

	task, err := store.CreateTask(ctx, TaskTypeDataSync, "600519.SS", TriggerManual, 0)
	if err != nil {
		t.Fatalf("create sync task: %v", err)
	}
	if task.Status != TaskStatusPending {
		t.Fatalf("unexpected task status: %s", task.Status)
	}

	tasks, err := store.ListDataSyncTasks(ctx, 10)
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}
}

func TestIngestCorporateActions(t *testing.T) {
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	divDate := time.Date(2024, 8, 12, 0, 0, 0, 0, time.UTC)
	splitDate := time.Date(2020, 8, 31, 0, 0, 0, 0, time.UTC)

	if err := store.IngestCorporateActions(ctx, "AAPL", MarketUS, nil, "v1"); err != nil {
		t.Fatalf("empty ingest: %v", err)
	}

	if err := store.IngestCorporateActions(ctx, "AAPL", MarketUS, []CorporateAction{
		{
			ActionDate: divDate,
			ActionType: ActionTypeDividend,
			CashAmount: 0.25,
			Source:     "yfinance",
		},
		{
			ActionDate: splitDate,
			ActionType: ActionTypeSplit,
			SplitRatio: 4,
			Source:     "yfinance",
		},
	}, "v1"); err != nil {
		t.Fatalf("ingest: %v", err)
	}

	// Upsert same dividend with a new amount.
	if err := store.IngestCorporateActions(ctx, "AAPL", MarketUS, []CorporateAction{
		{
			ActionDate: divDate,
			ActionType: ActionTypeDividend,
			CashAmount: 0.26,
			Source:     "yfinance",
		},
	}, "v2"); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	got, err := store.ListCorporateActions(ctx, "AAPL")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(got))
	}
	if got[0].ActionType != ActionTypeDividend || got[0].CashAmount != 0.26 {
		t.Fatalf("unexpected latest dividend: %+v", got[0])
	}
	if got[1].ActionType != ActionTypeSplit || got[1].SplitRatio != 4 {
		t.Fatalf("unexpected split: %+v", got[1])
	}
}
