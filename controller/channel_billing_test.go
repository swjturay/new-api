package controller

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetDeepSeekBalanceUSD(t *testing.T) {
	tests := []struct {
		name            string
		responseJSON    string
		usdExchangeRate float64
		want            float64
		wantErrContains string
	}{
		{
			name:            "prefers USD when USD precedes CNY",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"12.50"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            12.5,
		},
		{
			name:            "prefers USD when CNY precedes USD",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"},{"currency":"USD","total_balance":"12.50"}]}`,
			usdExchangeRate: 7.3,
			want:            12.5,
		},
		{
			name:            "converts CNY when USD is absent",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "converts CNY when USD balance is zero",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"0.00"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "converts CNY when zero USD follows CNY",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"},{"currency":"USD","total_balance":"0.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "returns zero when USD balance is zero and CNY is absent",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"0.00"}]}`,
			usdExchangeRate: 7.3,
			want:            0,
		},
		{
			name:            "returns error when USD and CNY are absent",
			responseJSON:    `{"balance_infos":[{"currency":"EUR","total_balance":"10.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "currency USD or CNY not found",
		},
		{
			name:            "returns USD parse error instead of falling back to CNY",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"invalid"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "invalid syntax",
		},
		{
			name:            "rejects NaN USD balance",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"NaN"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "USD balance must be finite",
		},
		{
			name:            "rejects negative USD balance",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"-1.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "USD balance must be non-negative",
		},
		{
			name:            "rejects positive infinity CNY balance",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"+Inf"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "CNY balance must be finite",
		},
		{
			name:            "rejects negative CNY balance",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"-7.30"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "CNY balance must be non-negative",
		},
		{
			name:            "returns error for non-positive CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 0,
			wantErrContains: "USD exchange rate must be greater than zero",
		},
		{
			name:            "rejects NaN CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: math.NaN(),
			wantErrContains: "USD exchange rate must be finite",
		},
		{
			name:            "rejects positive infinity CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: math.Inf(1),
			wantErrContains: "USD exchange rate must be finite",
		},
		{
			name:            "rejects CNY conversion overflow",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"1.7976931348623157e+308"}]}`,
			usdExchangeRate: math.SmallestNonzeroFloat64,
			wantErrContains: "converted USD balance must be finite",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var response DeepSeekUsageResponse
			require.NoError(t, common.Unmarshal([]byte(test.responseJSON), &response))

			balance, err := getDeepSeekBalanceUSD(response, test.usdExchangeRate)
			if test.wantErrContains != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), test.wantErrContains)
				return
			}

			require.NoError(t, err)
			assert.InDelta(t, test.want, balance, 1e-12)
		})
	}
}

func TestUpdateChannelNewAPIBalanceUsesTheSmallerRemainingQuota(t *testing.T) {
	for _, tc := range []struct {
		name    string
		usage   string
		want    float64
		wantErr string
	}{
		{name: "user quota below the key quota", usage: `{"code":true,"data":{"total_available":2000000,"unlimited_quota":false,"user_quota":{"total_available":500000}}}`, want: 0.5},
		{name: "key quota below the user quota", usage: `{"code":true,"data":{"total_available":500000,"unlimited_quota":false,"user_quota":{"total_available":2000000}}}`, want: 0.5},
		{name: "unlimited key uses the user quota", usage: `{"code":true,"data":{"total_available":0,"unlimited_quota":true,"user_quota":{"total_available":3000000}}}`, want: 3},
		{name: "key quota alone without user quota", usage: `{"code":true,"data":{"total_available":1500000,"unlimited_quota":false}}`, want: 1.5},
		{name: "unlimited key without user quota", usage: `{"code":true,"data":{"total_available":0,"unlimited_quota":true}}`, wantErr: "Allow querying user quota"},
		{name: "upstream rejects the key", usage: `{"success":false,"message":"invalid token"}`, wantErr: "invalid token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupSub2APIBalanceTest(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/usage/token/":
					assert.Equal(t, "Bearer sk-upstream", r.Header.Get("Authorization"))
					_, _ = w.Write([]byte(tc.usage))
				case "/api/status":
					assert.Empty(t, r.Header.Get("Authorization"), "the key is not sent to the public status endpoint")
					_, _ = w.Write([]byte(`{"success":true,"data":{"quota_per_unit":1000000}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			baseURL := server.URL + "/"
			channel := &model.Channel{Type: constant.ChannelTypeNewAPI, BaseURL: &baseURL, Key: "sk-upstream", Name: "new-api-upstream"}
			require.NoError(t, model.DB.Create(channel).Error)

			result, err := updateChannelBalance(channel)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.want, result.Balance, 1e-9)
			assert.InDelta(t, tc.want, channel.Balance, 1e-9)
		})
	}
}

func TestAdvancedCustomCPRBalanceRefresh(t *testing.T) {
	setupSub2APIBalanceTest(t)
	previousLogDB, previousCache, previousTransport := model.LOG_DB, common.MemoryCacheEnabled, http.DefaultTransport
	t.Cleanup(func() {
		model.LOG_DB, common.MemoryCacheEnabled, http.DefaultTransport = previousLogDB, previousCache, previousTransport
	})
	model.LOG_DB, common.MemoryCacheEnabled = model.DB, false
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	t.Cleanup(service.ConfigureCPRTelemetry)
	t.Setenv("CPR_ADMIN_BASE_URL", "https://cpr.test")
	t.Setenv("CPR_ADMIN_API_KEY", "fixture-admin")
	t.Setenv("CPR_SYNC_AUTO_LINKAGE", "false")
	service.ConfigureCPRTelemetry()

	used, syncs := 34, 0
	const matchedKeys = `[{"prefix":"fixture-key","groups":[{"id":"grp"}]}]`
	keys := matchedKeys
	failAccounts := false
	http.DefaultTransport = emailHTTPTransport(func(r *http.Request) (*http.Response, error) {
		var items string
		switch r.URL.Path {
		case "/api/admin/client-keys":
			syncs++
			items = keys
		case "/api/admin/accounts":
			if failAccounts {
				return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
			}
			items = fmt.Sprintf(`[{"id":"acct","enabled":true,"status":"normal","groups":[{"id":"grp"}],"quota":{"windows":[{"role":"primary","accountWide":true,"windowSeconds":604800,"usedPercent":%d}]}}]`, used)
		case "/api/admin/proxies":
			items = "[]"
		default:
			return nil, fmt.Errorf("unexpected balance request to %s", r.URL.Path)
		}
		body := `{"code":200,"data":{"items":` + items + `}}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	baseURL, autoBan := "https://CPR.test/v1", 1
	channel := model.Channel{Type: constant.ChannelTypeAdvancedCustom, BaseURL: &baseURL, Key: "fixture-key-1",
		AutoBan: &autoBan, Status: common.ChannelStatusEnabled,
		OtherSettings: `{"advanced_custom":{"advanced_routes":[{"incoming_path":"/v1/responses","upstream_path":"/v1/responses"}]}}`}
	require.NoError(t, model.DB.Create(&channel).Error)
	engine := gin.New()
	engine.GET("/api/channel/update_balance/:id", UpdateChannelBalance)
	refresh := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/update_balance/%d", channel.Id), nil))
		return rec
	}

	t.Run("badge", func(t *testing.T) {
		rec := refresh()
		require.Equal(t, http.StatusOK, rec.Code)
		var response struct {
			Success   bool
			Balance   *float64
			Telemetry model.ChannelCPRTelemetry  `json:"cpr_telemetry"`
			Detail    model.ChannelBalanceDetail `json:"balance_detail"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		require.True(t, response.Success, rec.Body.String())
		require.NotNil(t, response.Balance)
		assert.Zero(t, *response.Balance)
		assert.Equal(t, "acct", response.Telemetry.AccountID)
		require.Len(t, response.Detail.Windows, 1)
		assert.Equal(t, "Weekly quota", response.Detail.Windows[0].Name["en"])
		assert.Equal(t, 34., response.Detail.Windows[0].Used)
		assert.Empty(t, response.Detail.Error)

		failAccounts = true
		rec = refresh()
		failAccounts = false
		assert.Contains(t, rec.Body.String(), "CPR accounts returned HTTP 502")
		keys = "[]"
		defer func() { keys = matchedKeys }()
		rec = refresh()
		assert.Contains(t, rec.Body.String(), service.ErrCPRUnmatched.Error())
		stored, err := model.GetChannelById(channel.Id, false)
		require.NoError(t, err)
		assert.Equal(t, &response.Detail, stored.GetBalanceDetail())
	})
	t.Run("bulk", func(t *testing.T) {
		// The batch sync discovers this channel by key alone.
		keyOnly := model.Channel{Type: channel.Type, Key: "fixture-key-2", Status: common.ChannelStatusEnabled,
			AutoBan: &autoBan, OtherSettings: channel.OtherSettings}
		require.NoError(t, model.DB.Create(&keyOnly).Error)
		used, syncs = 48, 0
		_, err := updateAllChannelsBalance(t.Context(), func(int, int) {})
		require.NoError(t, err)
		assert.Equal(t, 1, syncs)
		for _, id := range []int{channel.Id, keyOnly.Id} {
			stored, err := model.GetChannelById(id, false)
			require.NoError(t, err)
			assert.Zero(t, stored.Balance)
			assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
			detail := stored.GetBalanceDetail()
			require.NotNil(t, detail)
			assert.Empty(t, detail.Error)
			require.Len(t, detail.Windows, 1)
			assert.Equal(t, 48., detail.Windows[0].Used)
		}
	})
}

func TestZhipuCodingPlanBalanceRefresh(t *testing.T) {
	setupSub2APIBalanceTest(t)
	oldLogDB, oldCache := model.LOG_DB, common.MemoryCacheEnabled
	client := service.GetHttpClient()
	if client == nil {
		client = http.DefaultClient
	}
	oldTransport := client.Transport
	t.Cleanup(func() {
		model.LOG_DB, common.MemoryCacheEnabled, client.Transport = oldLogDB, oldCache, oldTransport
	})
	model.LOG_DB, common.MemoryCacheEnabled = model.DB, false
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	t.Cleanup(service.ConfigureZhipuTelemetry)
	t.Setenv("ZHIPU_SYNC_ENABLED", "true")
	t.Setenv("ZHIPU_SYNC_AUTO_LINKAGE", "true")
	service.ConfigureZhipuTelemetry()

	var calls int
	body := `{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":27}]}}`
	client.Transport = emailHTTPTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, "https://open.bigmodel.cn/api/monitor/usage/quota/limit", r.URL.String())
		assert.Equal(t, "plan-key", r.Header.Get("Authorization"))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ch := model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: new("https://bigmodel.cn/api/coding/paas/v4"),
		Key: "plan-key", Status: common.ChannelStatusEnabled, AutoBan: new(1)}
	require.NoError(t, model.DB.Create(&ch).Error)
	engine := gin.New()
	engine.GET("/api/channel/update_balance/:id", UpdateChannelBalance)
	refresh := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/update_balance/%d", ch.Id), nil))
		require.Equal(t, http.StatusOK, rec.Code)
		return rec
	}
	var response struct {
		Success   bool
		Message   string
		Balance   *float64
		Telemetry model.ChannelZhipuTelemetry `json:"zhipu_telemetry"`
		Detail    model.ChannelBalanceDetail  `json:"balance_detail"`
	}
	require.NoError(t, common.Unmarshal(refresh().Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Empty(t, response.Message)
	require.NotNil(t, response.Balance)
	assert.Zero(t, *response.Balance)
	assert.Equal(t, "normal", response.Telemetry.Status)
	require.Len(t, response.Detail.Windows, 1)
	assert.Equal(t, 27., response.Detail.Windows[0].Used)

	body = `{"data":{"limits":[]}}`
	assert.Contains(t, refresh().Body.String(), "no usable quota windows")
	stored, err := model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	assert.Equal(t, &response.Detail, stored.GetBalanceDetail())

	body = `{"data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"percentage":43}]}}`
	_, err = updateAllChannelsBalance(t.Context(), func(_, _ int) {})
	require.NoError(t, err)
	assert.Equal(t, 3, calls, "bulk balance refresh probes this channel once")
	stored, err = model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	assert.Zero(t, stored.Balance)
	require.Len(t, stored.GetBalanceDetail().Windows, 1)
	assert.Equal(t, 43., stored.GetBalanceDetail().Windows[0].Used)
}
