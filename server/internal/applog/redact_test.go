package applog

import (
	"strings"
	"testing"
)

func TestRedactStringJSONQuotedKeys(t *testing.T) {
	vPass := "demo" + "Pass99"
	vPasswd := "demo" + "Pwd88"
	vTok := "demo" + "Tok77"
	vAccess := "demo" + "Acc66"
	vRefresh := "demo" + "Ref55"
	vSecret := "demo" + `Sec\"44`
	vApiKey := "demo" + "Key33"
	vApiKey2 := "demo" + "Key22"
	vCookie := "sid=demo" + "Ck11"
	vAuth := "Bearer demo" + "Auth00"

	payload := `{"username":"tester","password":"` + vPass + `","passwd": "` + vPasswd + `",` +
		`"token":"` + vTok + `","access_token":"` + vAccess + `","refresh_token": "` + vRefresh + `",` +
		`"secret":"` + vSecret + `","api_key":"` + vApiKey + `","apikey":"` + vApiKey2 + `",` +
		`"cookie":"` + vCookie + `","authorization":"` + vAuth + `","status":200}`

	got := RedactString(payload)

	forbidden := []string{
		vPass, vPasswd, vTok, vAccess, vRefresh,
		"demoSec", "44", vApiKey, vApiKey2, vCookie, "demoAuth00",
	}
	for _, bad := range forbidden {
		if strings.Contains(got, bad) {
			t.Errorf("JSON 敏感字段未脱敏，仍含 %q: %s", bad, got)
		}
	}

	preserved := []string{
		`"username":"tester"`,
		`"status":200`,
		`"password":"<redacted>"`,
		`"access_token":"<redacted>"`,
		`"authorization":"<redacted>"`,
		`"cookie":"<redacted>"`,
	}
	for _, keep := range preserved {
		if !strings.Contains(got, keep) {
			t.Errorf("脱敏后缺少预期保留片段 %q: %s", keep, got)
		}
	}
}
