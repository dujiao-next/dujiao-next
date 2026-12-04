package epay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueryOrderV2SuccessAndNumericFields(t *testing.T) {
	merchantPriv, merchantPub := generateEpayRSAKeyPair(t)
	platformPriv, platformPub := generateEpayRSAKeyPair(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != epayQueryPathV2 {
			t.Fatalf("path = %s, want %s", r.URL.Path, epayQueryPathV2)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		reqParams := map[string]string{}
		for k, vals := range r.PostForm {
			if len(vals) > 0 {
				reqParams[k] = vals[0]
			}
		}
		if reqParams["pid"] != "1001" || reqParams["trade_no"] != "202611300001" {
			t.Fatalf("unexpected request params: %#v", reqParams)
		}
		if _, hasOutTradeNo := reqParams["out_trade_no"]; hasOutTradeNo {
			t.Fatalf("expected only trade_no sent when both TradeNo and OutTradeNo provided: %#v", reqParams)
		}
		if err := verifyRSA(buildSignContent(reqParams), reqParams["sign"], merchantPub); err != nil {
			t.Fatalf("request signature invalid: %v", err)
		}

		// 使用纯整数 timestamp/pid/status，验证 UseNumber 不会转成 float64 科学计数法破坏验签。
		signPayload := map[string]string{
			"code":         "0",
			"msg":          "success",
			"trade_no":     "202611300001",
			"out_trade_no": "DJP-V2-QUERY-1",
			"type":         "alipay",
			"status":       "1",
			"pid":          "1001",
			"money":        "10.00",
			"clientip":     "203.0.113.88",
			"buyer":        "openid-001",
			"timestamp":    "1721206072",
		}
		respSign, err := signRSA(buildSignContent(signPayload), platformPriv)
		if err != nil {
			t.Fatalf("sign response failed: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":         0,
			"msg":          "success",
			"trade_no":     "202611300001",
			"out_trade_no": "DJP-V2-QUERY-1",
			"type":         "alipay",
			"status":       1,
			"pid":          1001,
			"money":        "10.00",
			"clientip":     "203.0.113.88",
			"buyer":        "openid-001",
			"timestamp":    1721206072,
			"sign":         respSign,
			"sign_type":    "RSA",
		})
	}))
	defer server.Close()

	cfg := &Config{
		GatewayURL:  server.URL,
		EpayVersion: VersionV2,
		MerchantID:  "1001",
		PrivateKey:  merchantPriv,
		PublicKey:   platformPub,
		SignType:    epaySignTypeRSA,
	}

	res, err := QueryOrder(context.Background(), cfg, QueryInput{
		OutTradeNo: "DJP-V2-QUERY-1",
		TradeNo:    "202611300001",
	})
	if err != nil {
		t.Fatalf("QueryOrder v2 failed: %v", err)
	}
	if res.Status != 1 || res.ClientIP != "203.0.113.88" || res.TradeNo != "202611300001" || res.OutTradeNo != "DJP-V2-QUERY-1" {
		t.Fatalf("unexpected query result: %#v", res)
	}

	// 仅传 OutTradeNo 时只发送 out_trade_no
	serverOnlyOut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("out_trade_no") != "DJP-V2-ONLY-OUT" || r.PostForm.Get("trade_no") != "" {
			t.Fatalf("expected only out_trade_no, got %#v", r.PostForm)
		}
		signPayload := map[string]string{
			"code": "0", "trade_no": "T-ONLY-OUT", "out_trade_no": "DJP-V2-ONLY-OUT",
			"status": "1", "pid": "1001", "clientip": "203.0.113.89", "timestamp": "1721206072",
		}
		respSign, _ := signRSA(buildSignContent(signPayload), platformPriv)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0, "trade_no": "T-ONLY-OUT", "out_trade_no": "DJP-V2-ONLY-OUT",
			"status": 1, "pid": 1001, "clientip": "203.0.113.89", "timestamp": 1721206072,
			"sign": respSign, "sign_type": "RSA",
		})
	}))
	defer serverOnlyOut.Close()
	cfgOnlyOut := *cfg
	cfgOnlyOut.GatewayURL = serverOnlyOut.URL
	resOnlyOut, err := QueryOrder(context.Background(), &cfgOnlyOut, QueryInput{OutTradeNo: "DJP-V2-ONLY-OUT"})
	if err != nil || resOnlyOut.ClientIP != "203.0.113.89" {
		t.Fatalf("only out_trade_no query failed: res=%#v err=%v", resOnlyOut, err)
	}
}

func TestQueryOrderV2Errors(t *testing.T) {
	merchantPriv, _ := generateEpayRSAKeyPair(t)
	platformPriv, platformPub := generateEpayRSAKeyPair(t)
	_, otherPub := generateEpayRSAKeyPair(t)

	t.Run("signature invalid", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":0,"trade_no":"T1","out_trade_no":"O1","status":1,"pid":1001,"timestamp":1721206072,"sign":"invalid-sig","sign_type":"RSA"}`))
		}))
		defer server.Close()

		_, err := QueryOrder(context.Background(), &Config{
			GatewayURL: server.URL, EpayVersion: VersionV2, MerchantID: "1001",
			PrivateKey: merchantPriv, PublicKey: platformPub,
		}, QueryInput{OutTradeNo: "O1"})
		if !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("err = %v, want ErrSignatureInvalid", err)
		}
	})

	t.Run("code nonzero", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":-1,"msg":"order not found"}`))
		}))
		defer server.Close()

		_, err := QueryOrder(context.Background(), &Config{
			GatewayURL: server.URL, EpayVersion: VersionV2, MerchantID: "1001",
			PrivateKey: merchantPriv, PublicKey: platformPub,
		}, QueryInput{OutTradeNo: "O1"})
		if !errors.Is(err, ErrResponseInvalid) {
			t.Fatalf("err = %v, want ErrResponseInvalid", err)
		}
	})

	t.Run("pid mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payload := map[string]string{
				"code":         "0",
				"trade_no":     "T1",
				"out_trade_no": "O1",
				"status":       "1",
				"pid":          "9999",
				"timestamp":    "1721206072",
			}
			sig, _ := signRSA(buildSignContent(payload), platformPriv)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0, "trade_no": "T1", "out_trade_no": "O1", "status": 1, "pid": 9999, "timestamp": 1721206072, "sign": sig, "sign_type": "RSA",
			})
		}))
		defer server.Close()

		_, err := QueryOrder(context.Background(), &Config{
			GatewayURL: server.URL, EpayVersion: VersionV2, MerchantID: "1001",
			PrivateKey: merchantPriv, PublicKey: platformPub,
		}, QueryInput{OutTradeNo: "O1"})
		if !errors.Is(err, ErrResponseInvalid) {
			t.Fatalf("err = %v, want ErrResponseInvalid", err)
		}
	})

	t.Run("wrong public key", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payload := map[string]string{
				"code": "0", "trade_no": "T1", "out_trade_no": "O1", "status": "1", "pid": "1001", "timestamp": "1721206072",
			}
			sig, _ := signRSA(buildSignContent(payload), platformPriv)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0, "trade_no": "T1", "out_trade_no": "O1", "status": 1, "pid": 1001, "timestamp": 1721206072, "sign": sig, "sign_type": "RSA",
			})
		}))
		defer server.Close()

		_, err := QueryOrder(context.Background(), &Config{
			GatewayURL: server.URL, EpayVersion: VersionV2, MerchantID: "1001",
			PrivateKey: merchantPriv, PublicKey: otherPub,
		}, QueryInput{OutTradeNo: "O1"})
		if !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("err = %v, want ErrSignatureInvalid", err)
		}
	})
}

func TestQueryOrderV1SuccessAndFallbacks(t *testing.T) {
	t.Run("success with clientip", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != epayQueryPathV1 {
				t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			q := r.URL.Query()
			if q.Get("act") != "order" || q.Get("pid") != "1001" || q.Get("key") != "secret-v1" || q.Get("out_trade_no") != "O-V1-1" {
				t.Fatalf("unexpected query params: %v", q)
			}
			_, _ = w.Write([]byte(`{"code":1,"msg":"succ","trade_no":"T-V1-1","out_trade_no":"O-V1-1","status":"1","money":"5.00","clientip":"198.51.100.12","ip":"198.51.100.99"}`))
		}))
		defer server.Close()

		res, err := QueryOrder(context.Background(), &Config{
			GatewayURL:  server.URL,
			EpayVersion: VersionV1,
			MerchantID:  "1001",
			MerchantKey: "secret-v1",
		}, QueryInput{OutTradeNo: "O-V1-1"})
		if err != nil {
			t.Fatalf("QueryOrder v1 failed: %v", err)
		}
		if res.Status != 1 || res.ClientIP != "198.51.100.12" {
			t.Fatalf("unexpected result: %#v", res)
		}
	})

	t.Run("fallback to ip field", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":"1","trade_no":"T-V1-2","out_trade_no":"O-V1-2","status":1,"ip":"198.51.100.34"}`))
		}))
		defer server.Close()

		res, err := QueryOrder(context.Background(), &Config{
			GatewayURL:  server.URL,
			EpayVersion: VersionV1,
			MerchantID:  "1001",
			MerchantKey: "secret-v1",
		}, QueryInput{OutTradeNo: "O-V1-2"})
		if err != nil {
			t.Fatalf("QueryOrder v1 fallback failed: %v", err)
		}
		if res.ClientIP != "198.51.100.34" {
			t.Fatalf("ClientIP = %q, want 198.51.100.34", res.ClientIP)
		}
	})

	t.Run("code not 1 and http error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("out_trade_no") == "HTTP-ERR" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte(`{"code":-1,"msg":"not found"}`))
		}))
		defer server.Close()

		cfg := &Config{
			GatewayURL:  server.URL,
			EpayVersion: VersionV1,
			MerchantID:  "1001",
			MerchantKey: "secret-v1",
		}
		if _, err := QueryOrder(context.Background(), cfg, QueryInput{OutTradeNo: "MISSING"}); !errors.Is(err, ErrResponseInvalid) {
			t.Fatalf("err = %v, want ErrResponseInvalid", err)
		}
		if _, err := QueryOrder(context.Background(), cfg, QueryInput{OutTradeNo: "HTTP-ERR"}); !errors.Is(err, ErrRequestFailed) {
			t.Fatalf("err = %v, want ErrRequestFailed", err)
		}
	})
}
