package config

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestFiniteStudioAndRenewal(t *testing.T) {
	c := Default(ModeDesktop)
	c.Server.AllowedOrigins = []string{"http://*"}
	if c.Validate() == nil {
		t.Error("wildcard accepted")
	}
	for _, ttl := range []time.Duration{time.Second, time.Minute, 2 * time.Minute} {
		m := ResolveMediaConfig(MediaConfig{TicketTTL: ttl, TicketRenewSkew: ttl})
		if m.TicketRenewSkew >= ttl || m.TicketRenewSkew <= 0 {
			t.Error("invalid skew", m.TicketRenewSkew)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for i := 0; i < reflect.TypeOf(c.Studio).NumField(); i++ {
			cfg := Default(ModeDesktop)
			st := reflect.ValueOf(&cfg.Studio).Elem()
			if st.Field(i).Kind() == reflect.Float64 {
				st.Field(i).SetFloat(v)
				if cfg.Validate() == nil {
					t.Error(st.Type().Field(i).Name, v)
				}
			}
		}
	}
}
