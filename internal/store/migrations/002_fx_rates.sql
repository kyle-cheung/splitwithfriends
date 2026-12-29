CREATE TABLE IF NOT EXISTS fx_rates (
    rate_date TEXT NOT NULL,
    base_currency TEXT NOT NULL,
    quote_currency TEXT NOT NULL,
    rate_decimal TEXT NOT NULL,
    source TEXT NOT NULL,
    fetched_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (rate_date, base_currency, quote_currency)
);

CREATE INDEX IF NOT EXISTS idx_fx_rates_pair_date
    ON fx_rates(base_currency, quote_currency, rate_date DESC);
