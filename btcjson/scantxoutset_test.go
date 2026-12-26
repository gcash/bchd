// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package btcjson

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestScantxoutsetCmdMarshalUnmarshal(t *testing.T) {
	rangeVal := 10
	objects := []ScantxoutsetScanObject{
		{Desc: "raw(00)"},
		{Desc: "pkh(x)", Range: &rangeVal},
	}
	cmd := NewScantxoutsetCmd("start", objects)
	marshalled, err := MarshalCmd("1.0", 1, cmd)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"jsonrpc":"1.0","method":"scantxoutset","params":["start",["raw(00)",{"desc":"pkh(x)","range":10}]],"id":1}`
	if string(marshalled) != want {
		t.Fatalf("marshalled = %s, want %s", marshalled, want)
	}

	var request Request
	if err := json.Unmarshal(marshalled, &request); err != nil {
		t.Fatal(err)
	}
	unmarshalled, err := UnmarshalCmd(&request)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(unmarshalled, cmd) {
		t.Fatalf("unmarshalled = %#v, want %#v", unmarshalled, cmd)
	}

	// status without scanobjects, as BCHN allows.
	status := NewScantxoutsetCmd("status", nil)
	marshalled, err = MarshalCmd("1.0", 2, status)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"jsonrpc":"1.0","method":"scantxoutset","params":["status"],"id":2}`
	if string(marshalled) != want {
		t.Fatalf("status marshalled = %s, want %s", marshalled, want)
	}
	if err := json.Unmarshal(marshalled, &request); err != nil {
		t.Fatal(err)
	}
	unmarshalled, err = UnmarshalCmd(&request)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(unmarshalled, status) {
		t.Fatalf("status unmarshalled = %#v, want %#v", unmarshalled, status)
	}

	// NewCmd with scan objects builds the same command.
	cmd2, err := NewCmd("scantxoutset", "start", objects)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cmd2, cmd) {
		t.Fatalf("NewCmd = %#v, want %#v", cmd2, cmd)
	}
}

func TestScantxoutsetScanObjectErrors(t *testing.T) {
	for _, test := range []struct {
		raw  string
		want string
	}{
		{"5", "scan object needs to be either a string or an object"},
		{"null", "scan object needs to be either a string or an object"},
		{`["raw(00)"]`, "scan object needs to be either a string or an object"},
		{`{}`, "descriptor needs to be provided in scan object"},
		{`{"range": 5}`, "descriptor needs to be provided in scan object"},
	} {
		var obj ScantxoutsetScanObject
		err := json.Unmarshal([]byte(test.raw), &obj)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("json %s: got err %v, want %q", test.raw, err, test.want)
		}
	}

	var obj ScantxoutsetScanObject
	if err := json.Unmarshal([]byte(`"raw(00)"`), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Desc != "raw(00)" || obj.Range != nil {
		t.Errorf("string scan object = %+v", obj)
	}
	if err := json.Unmarshal([]byte(`{"desc":"pkh(x)","range":3}`), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Desc != "pkh(x)" || obj.Range == nil || *obj.Range != 3 {
		t.Errorf("object scan object = %+v", obj)
	}
}

func TestScantxoutsetResultJSON(t *testing.T) {
	result := ScantxoutsetResult{
		Success:       true,
		SearchedItems: 42,
		Height:        101,
		Ticks:         60060,
		BestBlock:     "ff",
		Unspents: []ScantxoutsetUnspent{{
			Txid:               "00",
			Vout:               1,
			ScriptPubKey:       "51",
			Amount:             0.003,
			Coinbase:           true,
			Height:             100,
			Ticks:              60000,
			BlockHash:          "ee",
			Confirmations:      2,
			ConfirmationsTicks: 660,
			TokenData: &TokenDataResult{
				Category: "01",
				Amount:   "7",
				NFT: &NFTResult{
					Capability: "mutable",
					Commitment: "beef",
				},
			},
		}},
		TotalAmount:       0.003,
		TokenTotalAmounts: map[string]string{"01": "7"},
	}
	got, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"success":true,"searched_items":42,"height":101,"ticks":60060,"bestblock":"ff","unspents":[{"txid":"00","vout":1,"scriptPubKey":"51","amount":0.003,"coinbase":true,"height":100,"ticks":60000,"blockhash":"ee","confirmations":2,"confirmations_ticks":660,"tokenData":{"category":"01","amount":"7","nft":{"capability":"mutable","commitment":"beef"}}}],"total_amount":0.003,"token_total_amounts":{"01":"7"}}`
	if string(got) != want {
		t.Fatalf("marshalled = %s, want %s", got, want)
	}

	// token_total_amounts and tokenData are omitted when absent.
	result = ScantxoutsetResult{Unspents: []ScantxoutsetUnspent{}}
	got, err = json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "token_total_amounts") ||
		!strings.Contains(string(got), `"unspents":[]`) {
		t.Fatalf("empty result = %s", got)
	}
}
