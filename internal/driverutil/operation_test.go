// Copyright (C) MongoDB, Inc. 2025-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package driverutil

import (
	"context"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
)

func TestCalculateMaxTimeMS(t *testing.T) {
	tests := []struct {
		name         string
		timeout      time.Duration // context deadline relative to now; 0 means no deadline
		rttMin       time.Duration
		wantZero     bool
		wantOk       bool
		wantPositive bool
		wantExact    int64
	}{
		{
			name:         "no deadline",
			rttMin:       10 * time.Millisecond,
			wantZero:     true,
			wantOk:       true,
			wantPositive: false,
		},
		{
			name:         "deadline expired",
			timeout:      -1 * time.Second,
			wantZero:     true,
			wantOk:       false,
			wantPositive: false,
		},
		{
			name:         "remaining timeout < rttMin",
			timeout:      1 * time.Millisecond,
			rttMin:       10 * time.Millisecond,
			wantZero:     true,
			wantOk:       false,
			wantPositive: false,
		},
		{
			name:         "normal positive result",
			timeout:      100 * time.Millisecond,
			wantZero:     false,
			wantOk:       true,
			wantPositive: true,
		},
		{
			name:         "beyond maxInt32",
			timeout:      time.Duration(math.MaxInt32+1000) * time.Millisecond,
			wantZero:     true,
			wantOk:       true,
			wantPositive: false,
		},
		{
			name:      "round up to 1ms",
			timeout:   999 * time.Microsecond,
			wantOk:    true,
			wantExact: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The bubble's fake clock only advances when every goroutine in it
			// is blocked, so no time passes between creating the deadline and
			// calling CalculateMaxTimeMS.
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				if tt.timeout != 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tt.timeout)
					defer cancel()
				}

				got, got1 := CalculateMaxTimeMS(ctx, tt.rttMin)

				assert.Equal(t, tt.wantOk, got1)

				if tt.wantExact > 0 && got != tt.wantExact {
					t.Errorf("CalculateMaxTimeMS() got = %v, want %v", got, tt.wantExact)
				}

				if tt.wantZero && got != 0 {
					t.Errorf("CalculateMaxTimeMS() got = %v, want 0", got)
				}

				if !tt.wantZero && got == 0 {
					t.Errorf("CalculateMaxTimeMS() got = %v, want > 0", got)
				}

				if !tt.wantZero && tt.wantPositive && got <= 0 {
					t.Errorf("CalculateMaxTimeMS() got = %v, want > 0", got)
				}
			})
		})
	}
}
