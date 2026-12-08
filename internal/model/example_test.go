package model_test

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jld2015/wavio/internal/model"
)

// Example shows the exact bytes an app signs for an approval, so app
// authors can check their own canonicalization against it.
func Example() {
	ask := model.Ask{
		ID: "01JF3Q8Z5W7G2K4M9P6R1T3V5X", Agent: "otto.accounting@fernhill.example", Mode: "live",
		Action: &model.Action{Type: "erpnext.period-close", Params: json.RawMessage(`{"year": "FY2026", "company": "Fernhill", "net": "-16350.00 ZAR"}`)},
	}
	ask.Action.Digest, _ = model.ActionDigest(ask.Mode, ask.Action)
	resp := model.Response{
		ID: "01JF3TB7M2Q8R5W9X3Y6Z1A4B7", Outcome: "answered",
		Value: json.RawMessage(`{"option": "approve"}`),
		At:    time.Date(2026, 12, 8, 7, 12, 44, 0, time.FixedZone("SAST", 2*3600)),
	}
	payload, _ := model.SigningPayload("sam@fernhill.example", &ask, &resp)
	fmt.Println(ask.Action.Digest)
	fmt.Println(string(payload))
	// Output:
	// sha-256=Nus7eXz38kcFqU2UwRjHxaDzGgEOt77UCkhSMTA97ZI
	// {"action_digest":"sha-256=Nus7eXz38kcFqU2UwRjHxaDzGgEOt77UCkhSMTA97ZI","agent":"otto.accounting@fernhill.example","ask":"01JF3Q8Z5W7G2K4M9P6R1T3V5X","at":"2026-12-08T05:12:44Z","follow_up":null,"hilp":"2027-01","mode":"live","outcome":"answered","principal":"sam@fernhill.example","purpose":"hilp.response","response":"01JF3TB7M2Q8R5W9X3Y6Z1A4B7","standing_rule":null,"value":{"option":"approve"}}
}
