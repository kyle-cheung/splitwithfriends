package main

import (
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func TestStoreOptionsMapsReadPoolSetting(t *testing.T) {
	cases := []struct {
		conns int
		want  store.Options
	}{
		{conns: 0, want: store.Options{SinglePool: true}},
		{conns: 1, want: store.Options{ReadMaxOpenConns: 1}},
		{conns: 4, want: store.Options{ReadMaxOpenConns: 4}},
		{conns: 32, want: store.Options{ReadMaxOpenConns: 32}},
	}
	for _, tc := range cases {
		if got := storeOptions(config.Config{DBReadMaxOpenConns: tc.conns}); got != tc.want {
			t.Errorf("storeOptions(%d) = %+v, want %+v", tc.conns, got, tc.want)
		}
	}
}

// config cannot import store, so it repeats the pool bounds; they must not drift.
func TestReadPoolBoundsMatchStore(t *testing.T) {
	if config.DefaultDBReadMaxOpenConns != store.DefaultReadMaxOpenConns {
		t.Errorf("default: config %d, store %d", config.DefaultDBReadMaxOpenConns, store.DefaultReadMaxOpenConns)
	}
	if config.MaxDBReadMaxOpenConns != store.MaxReadMaxOpenConns {
		t.Errorf("max: config %d, store %d", config.MaxDBReadMaxOpenConns, store.MaxReadMaxOpenConns)
	}
}
