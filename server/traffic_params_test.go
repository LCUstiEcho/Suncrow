package server

import (
	"testing"
)

func TestTrafficRequestBodyParamsForm(t *testing.T) {
	raw := "POST /login HTTP/1.1\nHost: example.com\nContent-Type: application/x-www-form-urlencoded\n\nusername=alice&password=s3cr3t&next=%2Fhome"
	params := trafficRequestBodyParams(raw)
	got := map[string]string{}
	for _, param := range params {
		got[param["name"].(string)] = param["value"].(string)
	}
	if got["username"] != "alice" {
		t.Errorf("username = %q", got["username"])
	}
	if got["password"] != "***" {
		t.Errorf("password should be masked, got %q", got["password"])
	}
	if got["next"] != "/home" {
		t.Errorf("next = %q", got["next"])
	}
}

func TestTrafficRequestBodyParamsJSON(t *testing.T) {
	raw := "POST /api HTTP/1.1\nHost: example.com\nContent-Type: application/json; charset=utf-8\n\n{\"email\":\"a@b.c\",\"api_key\":\"k1\",\"profile\":{\"plan\":\"pro\"}}"
	params := trafficRequestBodyParams(raw)
	got := map[string]map[string]any{}
	for _, param := range params {
		got[param["name"].(string)] = param
	}
	if got["email"]["value"] != "a@b.c" {
		t.Errorf("email = %v", got["email"])
	}
	if got["api_key"]["value"] != "***" {
		t.Errorf("api_key should be masked, got %v", got["api_key"])
	}
	if got["profile"]["type"] != "json" {
		t.Errorf("nested object should be typed json, got %v", got["profile"])
	}
}

func TestTrafficRequestBodyParamsMultipart(t *testing.T) {
	raw := "POST /upload HTTP/1.1\nHost: example.com\nContent-Type: multipart/form-data; boundary=XyZ\n\n--XyZ\nContent-Disposition: form-data; name=\"title\"\n\nhello\n--XyZ\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\n\nignored\n--XyZ--\n"
	params := trafficRequestBodyParams(raw)
	if len(params) != 1 {
		t.Fatalf("want 1 field, got %d: %v", len(params), params)
	}
	if params[0]["name"] != "title" || params[0]["value"] != "hello" {
		t.Errorf("unexpected params: %v", params)
	}
}

func TestTrafficRequestBodyParamsIgnoresUnsupported(t *testing.T) {
	raw := "GET / HTTP/1.1\nHost: example.com\n\n"
	if params := trafficRequestBodyParams(raw); len(params) != 0 {
		t.Fatalf("want no params, got %v", params)
	}
}
