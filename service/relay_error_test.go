package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShouldRetryRelayErrorHonorsChannelPinOnChannelError(t *testing.T) {
	err := types.NewError(errors.New("channel failed"), types.ErrorCodeChannelNoAvailableKey)
	for _, test := range []struct {
		name      string
		pin       *dto.ChannelPin
		wantRetry bool
	}{
		{name: "unrestricted channel error", wantRetry: true},
		{
			name: "single attempt pin suppresses channel error retry",
			pin: &dto.ChannelPin{
				ChannelId: 1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt,
			},
			wantRetry: false,
		},
		{
			name: "origin task pin permits retry on the same channel",
			pin: &dto.ChannelPin{
				ChannelId: 1, Source: dto.PinSourceOriginTask, Rank: dto.PinRankOriginTask, RetryMode: dto.PinRetrySameChannel,
			},
			wantRetry: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if test.pin != nil {
				GetChannelConstraints(c).AddPin(*test.pin)
			}
			assert.Equal(t, test.wantRetry, ShouldRetryRelayError(c, err, 1))
		})
	}
}

func TestProcessChannelErrorMasksDisableReasonAndNotification(t *testing.T) {
	previousDB, previousType := model.DB, common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	previousAutoDisable, previousErrorLog := common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	previousNotifyLimit := constant.NotifyLimitCount
	previousClient, previousWorker := httpClient, system_setting.WorkerUrl
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
		common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = previousAutoDisable, previousErrorLog
		constant.NotifyLimitCount = previousNotifyLimit
		httpClient, system_setting.WorkerUrl = previousClient, previousWorker
		*fetch = previousFetch
	})
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = false, false
	common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = true, false
	constant.NotifyLimitCount = 10
	channel := &model.Channel{Name: "relay-review", Key: "fixture-key", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "test-model"}
	require.NoError(t, channel.Insert())
	notifications := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		notifications <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	httpClient, system_setting.WorkerUrl = server.Client(), ""
	fetch.EnableSSRFProtection = false
	settings, err := common.Marshal(kitdto.UserSetting{NotifyType: kitdto.NotifyTypeWebhook, WebhookUrl: server.URL})
	require.NoError(t, err)
	root := &model.User{Username: "notification-test-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Setting: string(settings)}
	require.NoError(t, database.Create(root).Error)
	notifyKey := fmt.Sprintf("%d:%s:%s", root.Id, formatNotifyType(channel.Id, common.ChannelStatusAutoDisabled), time.Now().Format("2006010215"))
	notifyLimitStore.Delete(notifyKey)
	t.Cleanup(func() { notifyLimitStore.Delete(notifyKey) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://private.example.com")
	apiErr := types.NewErrorWithStatusCode(errors.New("upstream https://private.example.com/path?token=review-token api_key:review-secret"), types.ErrorCodeChannelNoAvailableKey, http.StatusUnauthorized)
	ProcessChannelError(c, types.ChannelError{ChannelId: channel.Id, ChannelName: channel.Name, AutoBan: true}, apiErr, nil)
	var notification WebhookPayload
	select {
	case payload := <-notifications:
		require.NoError(t, common.Unmarshal(payload, &notification))
	case <-time.After(5 * time.Second):
		t.Fatal("automatic channel-disable notification was not delivered")
	}
	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, loaded.Status)
	wantReason := "status_code=401, upstream https://***.com/***?token=*** api_key:***"
	assert.Equal(t, wantReason, loaded.GetOtherInfo()["status_reason"])
	assert.Contains(t, notification.Content, wantReason)
	assert.NotContains(t, notification.Content, "review-token")
	assert.NotContains(t, notification.Content, "review-secret")
	assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
}

// Only addresses the admin configured are masked: a channel on the base URL
// new-api presets reaches a public official endpoint, and so do adaptors that
// build official endpoints themselves.
func TestUpstreamAddressesMaskOnlyConfiguredAddresses(t *testing.T) {
	for _, tc := range []struct {
		name        string
		channelType int
		baseURL     string
		origin      string
		proxyEnv    string
		message     string
		want        string
	}{
		{
			name:        "preset base URL stays readable",
			channelType: constant.ChannelTypeAnthropic,
			baseURL:     "https://api.anthropic.com",
			origin:      "https://api.anthropic.com",
			message:     "request to https://api.anthropic.com/v1/messages failed, see https://platform.claude.com/docs/en/build-with-claude/task-budgets",
			want:        "request to https://api.anthropic.com/v1/messages failed, see https://platform.claude.com/docs/en/build-with-claude/task-budgets",
		},
		{
			name:        "official endpoint built by the adaptor stays readable",
			channelType: constant.ChannelTypeVertexAi,
			origin:      "https://us-central1-aiplatform.googleapis.com",
			message:     "request to https://us-central1-aiplatform.googleapis.com/v1/projects failed",
			want:        "request to https://us-central1-aiplatform.googleapis.com/v1/projects failed",
		},
		{
			name:        "configured base URL is masked",
			channelType: constant.ChannelTypeOpenAI,
			baseURL:     "https://relay.private.example",
			origin:      "https://relay.private.example",
			message:     "request to https://relay.private.example/v1/chat/completions failed",
			want:        "request to https://***.example/***/***/*** failed",
		},
		{
			name:        "absolute Advanced Custom route is masked",
			channelType: constant.ChannelTypeAdvancedCustom,
			origin:      "https://route.private.example",
			message:     "dial tcp: lookup route.private.example: no such host",
			want:        "dial tcp: lookup ***.***.example: no such host",
		},
		{
			name:        "environment proxy is masked on a preset channel",
			channelType: constant.ChannelTypeAnthropic,
			baseURL:     "https://api.anthropic.com",
			proxyEnv:    "http://egress.private.invalid:8080",
			message:     "proxyconnect tcp: dial tcp: lookup egress.private.invalid: no such host",
			want:        "proxyconnect tcp: dial tcp: lookup ***.***.invalid: no such host",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", tc.proxyEnv)
			t.Setenv("HTTP_PROXY", "")
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.baseURL)
			common.SetContextKey(c, constant.ContextKeyUpstreamRequestOrigin, tc.origin)
			apiErr := types.NewErrorWithStatusCode(errors.New(tc.message), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway)

			assert.Equal(t, tc.want, apiErr.ToOpenAIError(common.UpstreamAddresses(c)...).Message)
		})
	}
}

func TestDecideRelayRetryReasons(t *testing.T) {
	upstream := func(status int) *types.NewAPIError {
		return types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, status)
	}
	for _, tc := range []struct {
		name    string
		err     *types.NewAPIError
		retries int
		setup   func(*gin.Context)
		want    PolicyDecision
	}{
		{name: "retry status matched", err: upstream(http.StatusTooManyRequests), retries: 1, want: PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}},
		{name: "status outside retry rules", err: upstream(http.StatusBadRequest), retries: 1, want: PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}},
		{name: "attempt budget exhausted", err: upstream(http.StatusTooManyRequests), retries: 0, want: PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}},
		{name: "always skipped status", err: upstream(http.StatusGatewayTimeout), retries: 1, want: PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}},
		{name: "success status never retries", err: upstream(http.StatusOK), retries: 1, want: PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}},
		{name: "skip retry error", err: types.NewErrorWithStatusCode(errors.New("local"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry()), retries: 1, want: PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}},
		{name: "channel error retries without budget", err: types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey), retries: 0, want: PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}},
		{name: "single attempt pin", err: upstream(http.StatusTooManyRequests), retries: 1, setup: func(c *gin.Context) {
			GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: 1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
		}, want: PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}},
		{name: "strict session", err: upstream(http.StatusTooManyRequests), retries: 1, setup: func(c *gin.Context) {
			c.Set(ginKeyChannelAffinitySkipRetry, true)
			RequestPolicy(c).SessionModeSource = "global"
		}, want: PolicyDecision{Action: "stop", Reason: "strict_session", Source: "global"}},
		{name: "nil error", retries: 1, want: PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if tc.setup != nil {
				tc.setup(c)
			}
			decision := DecideRelayRetry(c, tc.err, tc.retries)
			assert.Equal(t, tc.want, decision)
			assert.Equal(t, tc.want.Action == "retry", ShouldRetryRelayError(c, tc.err, tc.retries))
		})
	}
}

func TestDecideRelayRetryAllowsFourPreOutputSwitches(t *testing.T) {
	err := PreOutputOverload(nil, "server overloaded")
	for switches := range MaxPreOutputSwitches {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		common.SetContextKey(c, constant.ContextKeyPreOutputSwitches, switches)
		assert.Equal(t, "retry", DecideRelayRetry(c, err, 1).Action, "switch %d", switches)
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyPreOutputSwitches, MaxPreOutputSwitches)
	assert.Equal(t, "stop", DecideRelayRetry(c, err, 1).Action)
}

func TestRequestPolicyEventsReachLogAdminInfo(t *testing.T) {
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	common.AutomaticDisableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previousAutoDisable })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("auto_ban", true)
	c.Set("channel_id", 7)
	state := RequestPolicy(c)
	state.BeginAttempt(&model.Channel{Id: 7}, "default")
	apiErr := types.NewOpenAIError(errors.New("invalid credential"), types.ErrorCodeBadResponseStatusCode, http.StatusUnauthorized)
	RecordPolicyFailure(c, 7, apiErr, DecideRelayRetry(c, apiErr, 0))

	failed := model.NewLogOther()
	AppendRelayLogAdminInfo(c, nil, failed)
	events, ok := failed.Snapshot()["admin_info"].(map[string]any)["request_policy"].([]PolicyEvent)
	require.True(t, ok, "a failed relay exposes its decision events to administrators")
	require.Len(t, events, 3)
	assert.Equal(t, PolicyDecision{Action: "attempt", Reason: "channel_selected", Source: "routing"}, events[0].Decision)
	assert.Equal(t, "default", events[0].Group)
	assert.Equal(t, PolicyDecision{Action: "failure", Reason: "upstream_failure", Source: "upstream"}, events[1].Decision)
	assert.Equal(t, http.StatusUnauthorized, events[1].Status)
	assert.Equal(t, PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}, events[2].Decision)
	assert.Equal(t, "channel_disable_requested", events[2].Health, "the health entry follows the automatic disable rules")
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, true)
	RecordPolicyFailure(c, 7, apiErr, DecideRelayRetry(c, apiErr, 0))
	assert.Equal(t, "key_disable_requested", state.Events()[4].Health)

	state.BeginAttempt(&model.Channel{Id: 8}, "default")
	c.Set("channel_id", 8)
	MarkRequestPolicySuccess(c, nil)
	MarkRequestPolicySuccess(c, nil)
	succeeded := model.NewLogOther()
	AppendRelayLogAdminInfo(c, nil, succeeded)
	events, ok = succeeded.Snapshot()["admin_info"].(map[string]any)["request_policy"].([]PolicyEvent)
	require.True(t, ok, "a successful relay exposes its decision events to administrators")
	require.Len(t, events, 7, "the outcome is recorded once")
	assert.Equal(t, PolicyDecision{Action: "success", Reason: "request_completed", Source: "upstream"}, events[6].Decision)
	assert.Equal(t, 8, events[6].ChannelID)
	assert.Equal(t, 2, events[6].Attempt)
	assert.True(t, state.Successful)

	untouched, _ := gin.CreateTestContext(httptest.NewRecorder())
	other := model.NewLogOther()
	AppendRelayLogAdminInfo(untouched, nil, other)
	assert.NotContains(t, other.Snapshot()["admin_info"], "request_policy", "requests without decisions do not carry an empty record")
}

// Automatic disabling only reacts to failures that say something about the
// channel. Errors new-api raised itself before or without an upstream answer
// never disable it, even when their text matches a disable keyword, while
// upstream credential failures and channel errors still do.
func TestShouldDisableChannelIgnoresLocalErrors(t *testing.T) {
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	common.AutomaticDisableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previousAutoDisable })
	upstreamKeyErr := types.WithOpenAIError(types.OpenAIError{Message: "Incorrect API key provided", Type: "invalid_request_error", Code: "invalid_api_key"}, http.StatusUnauthorized)
	for _, tc := range []struct {
		name        string
		err         *types.NewAPIError
		source      string
		wantDisable bool
		wantRetry   bool
	}{
		{name: "upstream invalid key", err: upstreamKeyErr, source: "upstream", wantDisable: true, wantRetry: true},
		{name: "upstream keyword in a 403 response", err: types.NewOpenAIError(errors.New("Permission denied"), types.ErrorCodeBadResponseStatusCode, http.StatusForbidden), source: "upstream", wantDisable: true, wantRetry: true},
		{name: "upstream keyword in an adaptor-parsed body", err: types.NewError(errors.New("Your credit balance is too low"), types.ErrorCodeBadResponseBody), source: "upstream", wantDisable: true, wantRetry: false},
		{name: "channel key error", err: types.NewError(errors.New("invalid auth"), types.ErrorCodeChannelInvalidKey), source: "channel", wantDisable: true, wantRetry: true},
		{name: "channel model mapping error", err: types.NewError(errors.New("bad mapping"), types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry()), source: "channel", wantDisable: true, wantRetry: true},
		{name: "local 401 from request conversion", err: types.NewErrorWithStatusCode(errors.New("bad image"), types.ErrorCodeConvertRequestFailed, http.StatusUnauthorized), source: "local", wantDisable: false, wantRetry: true},
		{name: "local error carrying a disable keyword from client input", err: types.NewError(errors.New("fetch https://x.invalid/Permission denied failed"), types.ErrorCodeConvertRequestFailed), source: "local", wantDisable: false, wantRetry: true},
		{name: "override condition type mismatch", err: types.NewErrorWithStatusCode(errors.New("comparison failed for path temperature"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry()), source: "local", wantDisable: false, wantRetry: false},
		{name: "local wrapper around an upstream key error", err: types.NewErrorWithStatusCode(upstreamKeyErr, types.ErrorCodeInvalidRequest, http.StatusUnauthorized), source: "upstream", wantDisable: true, wantRetry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			assert.Equal(t, tc.source, RelayErrorSource(tc.err))
			assert.Equal(t, tc.wantDisable, ShouldDisableChannel(tc.err))
			assert.Equal(t, tc.wantRetry, DecideRelayRetry(c, tc.err, 1).Action == "retry")

			c.Set("auto_ban", true)
			RecordPolicyFailure(c, 7, tc.err, DecideRelayRetry(c, tc.err, 1))
			events := RequestPolicy(c).Events()
			require.Len(t, events, 2)
			assert.Equal(t, tc.source, events[0].ErrorSource)
			wantHealth := "unchanged"
			if tc.wantDisable {
				wantHealth = "channel_disable_requested"
			}
			assert.Equal(t, wantHealth, events[1].Health, "the logged health matches the disable decision")
		})
	}
}

type cprTransport func(*http.Request) (*http.Response, error)

func (transport cprTransport) RoundTrip(r *http.Request) (*http.Response, error) { return transport(r) }

func TestCPRQuotaRefreshRequiresConfirmedChannel(t *testing.T) {
	db := useProviderPluginDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&model.Log{})) })
	url := "https://cpr.test"
	ch := model.Channel{Key: "client-one", BaseURL: &url}
	other := model.Channel{Key: "client-two", BaseURL: &url}
	require.NoError(t, db.Create(&ch).Error)
	require.NoError(t, db.Create(&other).Error)
	previous := cpr
	t.Cleanup(func() { cpr = previous })
	s := &cprSync{base: url, key: "admin-fixture", status: CPRStatus{Configured: true, AutoLinkage: true}}
	cpr = s
	var fail bool
	accountStatus := "normal"
	var block chan struct{}
	var entered chan struct{}
	s.client = &http.Client{Transport: cprTransport(func(req *http.Request) (*http.Response, error) {
		if fail {
			return nil, errors.New("unreachable")
		}
		body := `{"code":200,"data":{"items":[]}}`
		switch req.URL.Path {
		case "/api/admin/client-keys":
			if block != nil {
				close(entered)
				select {
				case <-block:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			body = `{"code":200,"data":{"items":[{"prefix":"client-","groups":[{"id":"g"}]}]}}`
		case "/api/admin/accounts":
			body = fmt.Sprintf(`{"code":200,"data":{"items":[{"id":"account","enabled":true,"status":%q,"groups":[{"id":"g"}]}]}}`, accountStatus)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	refresh := func(code, message string) bool { return refreshCPRAfterQuotaError(ch.Id, code, "", message) }
	require.True(t, refresh("account_pool_quota_exhausted", ""))
	require.True(t, refresh("", "No eligible GATEWAY account has quota available"))
	const noEligible = "The gateway found no eligible account for this request."
	assert.True(t, isCPRQuotaSignal("", "", strings.ToUpper(noEligible)))
	for _, tc := range []struct {
		status, body string
		want         int
	}{
		{"normal", `{"error":{"type":"service_unavailable_error","message":"` + noEligible + `"}}`, common.ChannelStatusEnabled},
		{"quota_paused", noEligible, common.ChannelStatusAutoDisabled},
	} {
		t.Run(tc.status, func(t *testing.T) {
			accountStatus = tc.status
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			err := RelayHTTPError(c, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}, &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Equal(t, "upstream", RelayErrorSource(err))
			require.True(t, refresh(string(err.GetErrorCode()), err.Error()))
			stored, errDB := model.GetChannelById(ch.Id, false)
			require.NoError(t, errDB)
			require.NotNil(t, stored.GetCPRTelemetry())
			assert.Equal(t, tc.status, stored.GetCPRTelemetry().Status)
			assert.Equal(t, tc.want, stored.Status)
		})
	}
	accountStatus = "normal"
	require.False(t, refresh("", "unrelated rate limit"))
	fail = true
	require.False(t, refresh("quota_exhausted", ""))
	fail = false
	require.NoError(t, db.Model(&ch).Update("base_url", "https://elsewhere.test").Error)
	require.False(t, refresh("insufficient_quota", ""))
	require.NoError(t, db.Model(&ch).Update("base_url", url).Error)
	require.NoError(t, db.Model(&ch).Update("channel_info", model.ChannelInfo{IsMultiKey: true}).Error)
	require.False(t, refresh("usage_limit_reached", ""))
	require.NoError(t, db.Model(&ch).Update("channel_info", model.ChannelInfo{}).Error)
	require.NoError(t, db.Model(&ch).Update("key", "unmapped").Error)
	require.False(t, refresh("quota_exhausted", ""))
	require.NoError(t, db.Model(&ch).Update("key", "client-one").Error)
	s.status.AutoLinkage = false
	require.False(t, refresh("quota_exhausted", ""))
	s.status.AutoLinkage = true
	entered, block = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { _, err := SyncCPRTelemetry(ctx, other.Id); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("targeted sync ended early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	confirmed := refresh("quota_exhausted", "")
	close(block)
	require.NoError(t, <-done)
	assert.False(t, confirmed)
}

func TestCPRStatusUsesLockedRowAndUpdatesRouting(t *testing.T) {
	db := useNodeSync(t)
	common.MemoryCacheEnabled = true
	ch := model.Channel{Key: "status-fixture", Group: "default", Models: "test", OtherInfo: `{"cpr_telemetry":{"account_id":"acct","status":"error","synced_at":123}}`}
	require.NoError(t, ch.Insert())
	model.InitChannelCache()
	ch.CPRTelemetry = ch.GetCPRTelemetry()
	// The snapshot claims the channel is already disabled and opted out.
	// Both values have since changed on the node that owns the DB row.
	ch.Status, ch.AutoBan = common.ChannelStatusAutoDisabled, new(0)
	changed, err := model.UpdateCPRChannelStatus(&ch, common.ChannelStatusAutoDisabled, "CPR account error")
	require.NoError(t, err)
	require.True(t, changed)
	selected, err := model.GetRandomSatisfiedChannel("default", "test", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, selected)

	ch.Status = common.ChannelStatusEnabled
	ch.CPRTelemetry.Status = "normal"
	written, err := model.UpdateChannelCPRTelemetry(t.Context(), &ch, ch.CPRTelemetry)
	require.NoError(t, err)
	require.True(t, written)
	changed, err = model.UpdateCPRChannelStatus(&ch, common.ChannelStatusEnabled, "CPR account recovered")
	require.NoError(t, err)
	require.True(t, changed)
	selected, err = model.GetRandomSatisfiedChannel("default", "test", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, selected)
	assert.Equal(t, ch.Id, selected.Id)
	staleKey, staleURL := ch, ch
	staleKey.Key = "previous-key"
	staleURL.BaseURL = new("https://previous.test")
	for _, stale := range []*model.Channel{&staleKey, &staleURL} {
		changed, err := model.UpdateCPRChannelStatus(stale, common.ChannelStatusAutoDisabled, "stale")
		require.NoError(t, err)
		assert.False(t, changed)
	}

	// Manual disables must never be overridden by CPR linkage (regardless of auto_ban).
	for _, tc := range []struct{ status, autoBan, target int }{
		{common.ChannelStatusManuallyDisabled, 1, common.ChannelStatusEnabled},
		{common.ChannelStatusManuallyDisabled, 1, common.ChannelStatusAutoDisabled},
		{common.ChannelStatusManuallyDisabled, 0, common.ChannelStatusEnabled},
		{common.ChannelStatusManuallyDisabled, 0, common.ChannelStatusAutoDisabled},
	} {
		require.NoError(t, db.Model(&ch).Updates(map[string]any{"status": tc.status, "auto_ban": tc.autoBan}).Error)
		changed, err := model.UpdateCPRChannelStatus(&ch, tc.target, "stale")
		require.NoError(t, err)
		assert.False(t, changed)
		stored, err := model.GetChannelById(ch.Id, false)
		require.NoError(t, err)
		assert.Equal(t, tc.status, stored.Status)
	}

	// CPR linkage is decoupled from request-level auto_ban: auto_ban=0 still
	// auto-disables on unschedulable CPR status and auto-recovers on normal.
	require.NoError(t, db.Model(&ch).Updates(map[string]any{"status": common.ChannelStatusEnabled, "auto_ban": 0}).Error)
	changed, err = model.UpdateCPRChannelStatus(&ch, common.ChannelStatusAutoDisabled, "CPR account quota_paused")
	require.NoError(t, err)
	assert.True(t, changed)
	stored, err := model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)

	changed, err = model.UpdateCPRChannelStatus(&ch, common.ChannelStatusEnabled, "CPR account recovered")
	require.NoError(t, err)
	assert.True(t, changed)
	stored, err = model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)

	// Non-CPR auto-disables must not be re-enabled by CPR linkage.
	nonCPRInfo := `{"cpr_telemetry":{"account_id":"acct","status":"normal","synced_at":123},"status_reason":"upstream 401 unauthorized"}`
	require.NoError(t, db.Model(&ch).Updates(map[string]any{"status": common.ChannelStatusAutoDisabled, "auto_ban": 0, "other_info": nonCPRInfo}).Error)
	changed, err = model.UpdateCPRChannelStatus(&ch, common.ChannelStatusEnabled, "CPR account recovered")
	require.NoError(t, err)
	assert.False(t, changed)
	stored, err = model.GetChannelById(ch.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
}

func TestCPRLinkageDecoupledFromAutoBanAndMultiAccountPool(t *testing.T) {
	db := useNodeSync(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&model.Log{})) })
	common.MemoryCacheEnabled = true
	baseURL := "https://cpr-pool.test"
	zero := 0
	singleCh := model.Channel{Key: "single-key-001", BaseURL: &baseURL, Name: "cpr-exp-test", Group: "default", Models: "gpt-6.3-astra", Status: common.ChannelStatusEnabled, AutoBan: &zero}
	poolCh := model.Channel{Key: "pool-key-001", BaseURL: &baseURL, Name: "cpr-shared-test", Group: "default", Models: "gpt-6.3-astra", Status: common.ChannelStatusEnabled, AutoBan: &zero}
	require.NoError(t, singleCh.Insert())
	require.NoError(t, poolCh.Insert())
	model.InitChannelCache()

	previous := cpr
	t.Cleanup(func() { cpr = previous })
	s := &cprSync{base: baseURL, key: "admin-fixture", status: CPRStatus{Configured: true, AutoLinkage: true}}
	cpr = s

	singleStatus := "quota_paused"
	poolStatuses := []string{"quota_paused", "normal"}
	s.client = &http.Client{Transport: cprTransport(func(req *http.Request) (*http.Response, error) {
		body := `{"code":200,"data":{"items":[]}}`
		switch req.URL.Path {
		case "/api/admin/client-keys":
			body = `{"code":200,"data":{"items":[{"prefix":"single-key-","groups":[{"id":"g-single"}]},{"prefix":"pool-key-","groups":[{"id":"g-pool"}]}]}}`
		case "/api/admin/accounts":
			body = fmt.Sprintf(
				`{"code":200,"data":{"items":[{"id":"a-single","enabled":true,"status":%q,"groups":[{"id":"g-single"}]},{"id":"a-pool-1","enabled":true,"status":%q,"groups":[{"id":"g-pool"}]},{"id":"a-pool-2","enabled":true,"status":%q,"groups":[{"id":"g-pool"}]}]}}`,
				singleStatus, poolStatuses[0], poolStatuses[1],
			)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	// 1. Single-account auto_ban=0: quota_paused disables; Pool with 1/2 normal stays enabled.
	summary, err := SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.AutoDisabled)
	sSingle, err := model.GetChannelById(singleCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, sSingle.Status)
	sPool, err := model.GetChannelById(poolCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, sPool.Status)

	// 2. Pool with 0/2 schedulable (quota_paused + off_duty) auto-disables even with auto_ban=0.
	poolStatuses = []string{"quota_paused", "off_duty"}
	summary, err = SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.AutoDisabled)
	sPool, err = model.GetChannelById(poolCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, sPool.Status)

	// 3. When 1/2 pool account recovers to normal (and single recovers), both auto-re-enable.
	singleStatus = "normal"
	poolStatuses = []string{"quota_paused", "normal"}
	summary, err = SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 2, summary.AutoEnabled)
	sSingle, err = model.GetChannelById(singleCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, sSingle.Status)
	sPool, err = model.GetChannelById(poolCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, sPool.Status)

	// 4. Manual disable on pool channel must never be overridden by CPR recovery.
	require.NoError(t, db.Model(&poolCh).Update("status", common.ChannelStatusManuallyDisabled).Error)
	summary, err = SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 0, summary.AutoEnabled)
	sPool, err = model.GetChannelById(poolCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, sPool.Status)

	// 5. ProcessChannelError with AutoBan=false: non-CPR 429 must NOT disable, while CPR no eligible account triggers instant sync.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	toolRateLimitErr := RelayHTTPError(c, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}, &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_error","message":"You've exceeded the rate limit for the 'web_search_image' tool."}}`)),
	})
	ProcessChannelError(c, types.ChannelError{ChannelId: singleCh.Id, ChannelName: singleCh.Name, AutoBan: false}, toolRateLimitErr, nil)
	sSingle, err = model.GetChannelById(singleCh.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, sSingle.Status)

	singleStatus = "quota_paused"
	noEligibleErr := RelayHTTPError(c, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}, &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"service_unavailable_error","message":"The gateway found no eligible account for this request."}}`)),
	})
	ProcessChannelError(c, types.ChannelError{ChannelId: singleCh.Id, ChannelName: singleCh.Name, AutoBan: false}, noEligibleErr, nil)
	require.Eventually(t, func() bool {
		st, err := model.GetChannelById(singleCh.Id, false)
		return err == nil && st.Status == common.ChannelStatusAutoDisabled
	}, 2*time.Second, 20*time.Millisecond)
}

func TestZhipuRelayQuotaRefresh(t *testing.T) {
	db := useProviderPluginDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.SystemTask{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&model.Log{}, &model.SystemTask{})) })
	previous := zhipu
	t.Cleanup(func() { zhipu = previous })
	t.Setenv("ZHIPU_SYNC_ENABLED", "true")
	t.Setenv("ZHIPU_SYNC_AUTO_LINKAGE", "true")
	ConfigureZhipuTelemetry()
	for _, tc := range []struct {
		code, message    string
		frequency, quota bool
	}{
		{"1302", "quota", true, false},
		{"1303", "quota", true, false},
		{"1305", "quota", true, false},
		{"429", "您的账户已达到速率限制，请您控制请求频率", true, false},
		{"429", "rate_limit_exceeded", true, false},
		{"1308", "rate limit exceeded", false, true},
		{"1309", "", false, false},
		{"1310", "", false, true},
		{"1113", "rate limit exceeded", false, true},
		{"429", "周额度已用尽", false, true},
		{"429", "upstream returned an error", false, false},
	} {
		frequency, quota := zhipuRelayLimitSignals(tc.code, "", tc.message)
		assert.Equal(t, tc.frequency, frequency, tc)
		assert.Equal(t, tc.quota, quota, tc)
	}

	ch := model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: new("https://api.z.ai/api/coding/paas/v4"),
		Key: "private-fixture", Name: "glm", Group: "default", Models: "glm", AutoBan: new(1)}
	require.NoError(t, ch.Insert())
	require.NoError(t, db.Create(&model.Log{ChannelId: ch.Id, Type: model.LogTypeConsume, CreatedAt: time.Now().Unix()}).Error)
	for _, code := range []string{"1302", "1303", "1305"} {
		require.NoError(t, db.Create(&model.Log{ChannelId: ch.Id, Type: model.LogTypeError, Content: code, CreatedAt: time.Now().Unix()}).Error)
	}

	originalTransport := httpClient.Transport
	t.Cleanup(func() { httpClient.Transport = originalTransport })
	body := `{"data":{"limits":[{"type":"CREDIT_LIMIT","unit":6,"percentage":100}]}}`
	calls := 0
	httpClient.Transport = cprTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, "api.z.ai", r.URL.Host)
		assert.Equal(t, ch.Key, r.Header.Get("Authorization"))
		deadline, ok := r.Context().Deadline()
		assert.True(t, ok)
		assert.LessOrEqual(t, time.Until(deadline), zhipuProbeTimeout)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	channelErr := types.ChannelError{ChannelId: ch.Id, ChannelType: ch.Type, UsingKey: ch.Key, AutoBan: true}
	autoDisable, errorLog := common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = autoDisable, errorLog })
	common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = true, false
	disableCodes := operation_setting.AutomaticDisableStatusCodesToString()
	t.Cleanup(func() { require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString(disableCodes)) })
	require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString("429"))
	frequencyError := types.WithOpenAIError(types.OpenAIError{Code: 1302, Message: "quota unavailable"}, http.StatusTooManyRequests)
	require.True(t, ShouldDisableChannel(frequencyError))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ProcessChannelError(c, channelErr, frequencyError, nil)
	stored, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	assert.Zero(t, calls)
	channelErr.UsingKey = "rotated-old-key"
	require.False(t, handleZhipuRelayQuota(channelErr))
	assert.Zero(t, calls)
	channelErr.UsingKey = ch.Key
	require.True(t, handleZhipuRelayQuota(channelErr))
	assert.Equal(t, 1, calls)

	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
	telemetry := stored.GetZhipuTelemetry()
	require.NotNil(t, telemetry)
	assert.Equal(t, "quota_weekly_exhausted", telemetry.Status)
	assert.Equal(t, int64(4), telemetry.Requests1h)
	assert.Equal(t, int64(3), telemetry.RateLimit1h)
	var ability model.Ability
	require.NoError(t, db.Where("channel_id = ?", ch.Id).First(&ability).Error)
	assert.False(t, ability.Enabled)

	stale := *stored
	stale.Key = "stale-key"
	olderRecovery := &model.ChannelZhipuTelemetry{
		Status: "normal", SyncedAt: telemetry.SyncedAt + 1,
		ObservedAtUnixNano: telemetry.ObservedAtUnixNano - 1,
	}
	newerRecovery := *olderRecovery
	newerRecovery.ObservedAtUnixNano = telemetry.ObservedAtUnixNano + 1
	outcome, err := model.CommitZhipuObservation(context.Background(), &stale, &newerRecovery,
		common.ChannelStatusEnabled, "Zhipu stale credentials")
	require.NoError(t, err)
	assert.False(t, outcome.Written)
	outcome, err = model.CommitZhipuObservation(context.Background(), stored, olderRecovery,
		common.ChannelStatusEnabled, "Zhipu stale recovery")
	require.NoError(t, err)
	assert.False(t, outcome.Written)

	abilityError := errors.New("ability update failed")
	const failAbility = "test:zhipu-ability-update-failure"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(failAbility, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*model.Ability); ok {
			_ = tx.AddError(abilityError)
		}
	}))
	_, err = model.CommitZhipuObservation(context.Background(), stored, &newerRecovery,
		common.ChannelStatusEnabled, "Zhipu quota recovered")
	require.NoError(t, db.Callback().Update().Remove(failAbility))
	require.ErrorIs(t, err, abilityError)
	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, telemetry, stored.GetZhipuTelemetry())
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
	assert.Equal(t, "Zhipu Coding Plan quota_weekly_exhausted", stored.GetBalanceDetail().Error)
	require.NoError(t, db.Where("channel_id = ?", ch.Id).First(&ability).Error)
	assert.False(t, ability.Enabled)

	for _, limits := range []string{
		`[]`,
		`[{"type":"TOKENS_LIMIT","unit":3,"percentage":42},{"type":"TOKENS_LIMIT","unit":6,"percentage":"NaN"}]`,
		`[{"type":"TOKENS_LIMIT","unit":3,"percentage":42},{"type":"TOKENS_LIMIT","unit":6,"percentage":101}]`,
		`[{"type":"TOKENS_LIMIT","unit":3,"percentage":42},{"type":"TOKENS_LIMIT","unit":9,"percentage":42}]`,
		`[{"type":"CREDIT_LIMIT","unit":3,"percentage":42},{"type":"CREDIT_LIMIT","unit":3,"percentage":42}]`,
	} {
		body = `{"data":{"limits":` + limits + `}}`
		_, err = SyncZhipuTelemetry(context.Background(), ch.Id)
		assert.Error(t, err, limits)
		stored, err = model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		assert.Equal(t, telemetry, stored.GetZhipuTelemetry(), limits)
		assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status, limits)
	}

	body = `{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":42}]}}`
	assert.False(t, handleZhipuRelayQuota(channelErr))
	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	require.NoError(t, db.Where("channel_id = ?", ch.Id).First(&ability).Error)
	assert.True(t, ability.Enabled)

	require.True(t, model.UpdateChannelStatus(ch.Id, ch.Key, common.ChannelStatusAutoDisabled, "inference endpoint error"))
	summary, err := SyncZhipuTelemetry(context.Background(), ch.Id)
	require.NoError(t, err)
	assert.Zero(t, summary.AutoEnabled)
	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
	assert.Equal(t, "inference endpoint error", stored.GetOtherInfo()["status_reason"])

	for _, override := range []string{
		`{"Authorization":"Bearer different-fixture"}`,
		`{" authorization ":"Bearer {api_key}"}`,
		`{"BigModel-Organization":"{client_header:X-Organization}"}`,
		`{"bigmodel-project":"{client_header:X-Project}"}`,
	} {
		edit := model.Channel{Id: ch.Id, HeaderOverride: &override}
		require.NoError(t, edit.Update())
		assert.Nil(t, edit.GetZhipuTelemetry())
		before := calls
		_, err := SyncZhipuTelemetry(context.Background(), ch.Id)
		assert.ErrorIs(t, err, ErrZhipuUnmatched)
		assert.Equal(t, before, calls)
	}

	require.True(t, model.UpdateChannelStatus(ch.Id, "", common.ChannelStatusEnabled, "manual"))
	edit := model.Channel{Id: ch.Id, HeaderOverride: new(""), Tag: new("zhipu-fixture")}
	require.NoError(t, edit.Update())
	_, err = SyncZhipuTelemetry(context.Background(), ch.Id)
	require.NoError(t, err)
	require.NoError(t, model.EditChannelByTag("zhipu-fixture", nil, nil, nil, nil, nil, nil, nil, new(`{"bigmodel-organization":"new-org"}`)))
	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Nil(t, stored.GetZhipuTelemetry())
	assert.Nil(t, stored.GetBalanceDetail())
	logDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	logConn, err := logDB.DB()
	require.NoError(t, err)
	require.NoError(t, logConn.Close())
	model.LOG_DB = logDB
	body = `{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":6,"percentage":100}]}}`
	summary, err = SyncZhipuTelemetry(context.Background(), 0)
	assert.NoError(t, err)
	assert.Equal(t, 1, summary.Synced)
	assert.Equal(t, 1, summary.AutoDisabled)
	assert.Equal(t, []string{"failed to read Zhipu channel log counts"}, summary.Errors)
	stored, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
	if snapshot := stored.GetZhipuTelemetry(); assert.NotNil(t, snapshot) {
		assert.Zero(t, snapshot.Requests1h)
		assert.Equal(t, "quota_weekly_exhausted", snapshot.Status)
	}
}

type zhipuWaitContext struct {
	context.Context
	waiting chan<- struct{}
}

func (ctx zhipuWaitContext) Done() <-chan struct{} {
	select {
	case ctx.waiting <- struct{}{}:
	default:
	}
	return ctx.Context.Done()
}

func TestZhipuSharedProbeSurvivesCallerCancellation(t *testing.T) {
	useProviderPluginDatabase(t)
	ch := model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: new("glm-coding-plan"), Key: "fixture-key"}
	require.NoError(t, ch.Insert())
	s := &zhipuSync{slots: make(chan struct{}, 1)}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	started, release := make(chan struct{}, 1), make(chan struct{})
	releaseProbe := sync.OnceFunc(func() { close(release) })
	defer releaseProbe()
	var calls atomic.Int32
	oldTransport := httpClient.Transport
	t.Cleanup(func() { httpClient.Transport = oldTransport })
	httpClient.Transport = cprTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":42}]}}`))}, nil
		}
	})

	firstCtx, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.probe(firstCtx, &ch, zhipuLogCounts{})
		first <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}
	waiting := make(chan struct{}, 1)
	go func() {
		_, err := s.probe(zhipuWaitContext{Context: ctx, waiting: waiting}, &ch, zhipuLogCounts{})
		second <- err
	}()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("second caller did not join the probe")
	}
	cancelFirst()
	select {
	case err := <-first:
		require.ErrorIs(t, err, context.Canceled)
	case <-ctx.Done():
		t.Fatal("first caller did not stop waiting")
	}
	releaseProbe()
	require.NoError(t, <-second)
	assert.Equal(t, int32(1), calls.Load())
	stored, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	require.NotNil(t, stored.GetZhipuTelemetry())
	assert.Equal(t, "normal", stored.GetZhipuTelemetry().Status)
}

func TestRecordRelayErrorLogResolvesAutoGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useProviderPluginDatabase(t)
	prevLogDB := model.LOG_DB
	prevErrLog := constant.ErrorLogEnabled
	model.LOG_DB = model.DB
	constant.ErrorLogEnabled = true
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Log{}))
	t.Cleanup(func() {
		model.LOG_DB = prevLogDB
		constant.ErrorLogEnabled = prevErrLog
	})

	require.NoError(t, model.DB.Create(&model.User{Id: 116, Username: "auto-user", Group: "dept-001"}).Error)

	tests := []struct {
		name       string
		ctxGroup   string
		autoGroup  string
		usingGroup string
		nilInfo    bool
		wantGroup  string
	}{
		{
			name:       "auto token uses resolved relayInfo.UsingGroup",
			ctxGroup:   "auto",
			autoGroup:  "dept-001",
			usingGroup: "dept-001",
			wantGroup:  "dept-001",
		},
		{
			name:       "auto token falls back to context auto_group when relayInfo.UsingGroup is still auto",
			ctxGroup:   "auto",
			autoGroup:  "dept-001",
			usingGroup: "auto",
			wantGroup:  "dept-001",
		},
		{
			name:       "auto token with nil relayInfo uses context auto_group",
			ctxGroup:   "auto",
			autoGroup:  "dept-001",
			nilInfo:    true,
			wantGroup:  "dept-001",
		},
		{
			name:       "auto token before any channel selection keeps auto",
			ctxGroup:   "auto",
			autoGroup:  "",
			usingGroup: "auto",
			wantGroup:  "auto",
		},
		{
			name:       "explicit token group stays unchanged",
			ctxGroup:   "shared-deepseek",
			autoGroup:  "",
			usingGroup: "shared-deepseek",
			wantGroup:  "shared-deepseek",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, model.DB.Where("1 = 1").Delete(&model.Log{}).Error)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set("id", 116)
			c.Set("username", "auto-user")
			c.Set("token_name", "ble mesh")
			c.Set("token_id", 141)
			c.Set("original_model", "gpt-6-astra")
			c.Set("group", tc.ctxGroup)
			if tc.autoGroup != "" {
				common.SetContextKey(c, constant.ContextKeyAutoGroup, tc.autoGroup)
			}
			var info *relaycommon.RelayInfo
			if !tc.nilInfo {
				info = &relaycommon.RelayInfo{UsingGroup: tc.usingGroup}
			}
			apiErr := types.NewOpenAIError(errors.New("overloaded"), types.ErrorCodeBadResponseStatusCode, http.StatusServiceUnavailable)
			RecordRelayErrorLog(c, 32, apiErr, info)

			var stored model.Log
			require.NoError(t, model.DB.First(&stored).Error)
			assert.Equal(t, tc.wantGroup, stored.Group)
		})
	}
}

func TestZhipuPlanExpiredAutoDisablesWithoutQuotaFlapping(t *testing.T) {
	for _, tc := range []struct {
		code, message string
		want          bool
	}{
		{"1309", "", true},
		{"1309", "[1309][您的GLM Coding Plan套餐已到期，暂无法使用][trace]", true},
		{"", "您的GLM Coding Plan套餐已到期，暂无法使用，前往官方续订后即可恢复https://bigmodel.cn/claude-code。", true},
		{"429", "GLM Coding Plan subscription expired", true},
		{"1308", "5h quota exhausted", false},
		{"1302", "rate limit exceeded", false},
	} {
		assert.Equal(t, tc.want, isZhipuPlanExpiredSignal(tc.code, "", tc.message), tc)
	}

	db := useProviderPluginDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.SystemTask{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&model.Log{}, &model.SystemTask{})) })

	previous := zhipu
	t.Cleanup(func() { zhipu = previous })
	t.Setenv("ZHIPU_SYNC_ENABLED", "true")
	t.Setenv("ZHIPU_SYNC_AUTO_LINKAGE", "true")
	ConfigureZhipuTelemetry()

	autoDisable, errorLog := common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = autoDisable, errorLog })
	// Matches production where global AutomaticDisableChannelEnabled is false.
	common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = false, false

	ch := model.Channel{
		Type: constant.ChannelTypeZhipu_v4, BaseURL: new("https://open.bigmodel.cn/api/coding/paas/v4"),
		Key: "secret-zhipu-1309-key", Name: "zhipu-expired", Group: "shared-glm", Models: "glm-5.4", AutoBan: new(1),
	}
	require.NoError(t, ch.Insert())

	// Even when Zhipu's quota endpoint still reports normal 1% usage, 1309 must
	// disable the channel and subsequent telemetry sync must NOT re-enable it.
	originalTransport := httpClient.Transport
	t.Cleanup(func() { httpClient.Transport = originalTransport })
	httpClient.Transport = cprTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":1}]}}`)),
		}, nil
	})

	channelErr := types.ChannelError{ChannelId: ch.Id, ChannelType: ch.Type, ChannelName: ch.Name, UsingKey: ch.Key, AutoBan: true}
	expiredErr := types.WithOpenAIError(types.OpenAIError{
		Code:    "1309",
		Message: "[1309][您的GLM Coding Plan套餐已到期，暂无法使用] " + ch.Key,
	}, http.StatusTooManyRequests)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	ProcessChannelError(c, channelErr, expiredErr, nil)

	require.Eventually(t, func() bool {
		stored, err := model.GetChannelById(ch.Id, true)
		return err == nil && stored.Status == common.ChannelStatusAutoDisabled
	}, 2*time.Second, 20*time.Millisecond)

	stored, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Contains(t, stored.OtherInfo, "GLM Coding Plan expired (1309)")
	assert.NotContains(t, stored.OtherInfo, ch.Key)

	// Background Zhipu quota telemetry sync sees 1% (normal) and MUST keep it disabled.
	summary, err := zhipu.sync(context.Background(), ch.Id, nil)
	require.NoError(t, err)
	assert.Zero(t, summary.AutoEnabled)

	storedAfterSync, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, storedAfterSync.Status)
}
