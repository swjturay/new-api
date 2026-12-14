package relay

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDetachedImageContextStopsOnServerShutdown(t *testing.T) {
	shutdown, stop := context.WithCancel(t.Context())
	defer stop()
	parent, disconnect := context.WithCancel(context.WithValue(t.Context(), ServerShutdownContextKey{}, shutdown))
	defer disconnect()
	ctx, cancel := imageRequestContext(parent)
	defer cancel()
	disconnect()
	require.NoError(t, ctx.Err())
	stop()
	select {
	case <-ctx.Done():
		assert.ErrorIs(t, ctx.Err(), context.Canceled)
	case <-t.Context().Done():
		t.Fatal("server shutdown did not cancel the detached image request")
	}
}

func TestPrepareResponsesRequestDeepSeekEffectiveReasoning(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
	settings.PassThroughRequestEnabled = false
	const input = `[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"}]`
	for _, tc := range []struct {
		name, effort, override, endpoint         string
		passthrough, replaceInput, wantReasoning bool
		globalPassthrough                        bool
	}{
		{name: "override enables thinking", effort: "none", override: "high", wantReasoning: true},
		{name: "override disables thinking", effort: "high", override: "none"},
		{name: "override replaces history", effort: "high", override: "high", replaceInput: true, wantReasoning: true},
		{name: "no override", effort: "high", wantReasoning: true},
		{name: "thinking disabled", effort: "none"},
		{name: "third party endpoint", effort: "none", override: "high", endpoint: "https://other.example"},
		{name: "passthrough bypasses overrides and normalization", effort: "none", override: "high", passthrough: true},
		{name: "global passthrough bypasses normalization", effort: "high", globalPassthrough: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.PassThroughRequestEnabled = tc.globalPassthrough
			endpoint := tc.endpoint
			if endpoint == "" {
				endpoint = "https://API.DEEPSEEK.COM:443/v1"
			}
			raw := `{"model":"deepseek-flash","reasoning":{"effort":"` + tc.effort + `"},"input":` + input + `}`
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "deepseek-flash")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeDeepSeek)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, endpoint)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passthrough})
			if tc.override != "" {
				ops := []any{map[string]any{"path": "reasoning.effort", "mode": "set", "value": tc.override}, map[string]any{"path": "vendor_extension", "mode": "set", "value": "preserved"}}
				if tc.replaceInput {
					var replacement any
					require.NoError(t, common.Unmarshal([]byte(input), &replacement))
					ops = append(ops, map[string]any{"path": "input", "mode": "set", "value": replacement})
				}
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": ops})
			}
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := relaycommon.GenRelayInfoResponses(c, &req)
			_, body, closer, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			t.Cleanup(func() { require.NoError(t, closer.Close()) })
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			if tc.passthrough || tc.globalPassthrough {
				assert.JSONEq(t, raw, string(wire))
				return
			}
			wantEffort := tc.effort
			if tc.override != "" {
				wantEffort = tc.override
				assert.Equal(t, "preserved", gjson.GetBytes(wire, "vendor_extension").String())
			}
			assert.Equal(t, wantEffort, gjson.GetBytes(wire, "reasoning.effort").String())
			if tc.wantReasoning {
				assert.Equal(t, "reasoning", gjson.GetBytes(wire, "input.0.type").String())
				assert.Equal(t, " ", gjson.GetBytes(wire, "input.0.content.0.text").String())
				assert.Equal(t, "function_call", gjson.GetBytes(wire, "input.1.type").String())
			} else {
				assert.JSONEq(t, input, gjson.GetBytes(wire, "input").Raw)
			}
		})
	}
}

// finalizedEgressPlugin rejects a body whose first input item is reasoning,
// which only the DeepSeek finalizer adds to the test request.
const finalizedEgressPlugin = `export const meta = {apiVersion: 1, key: "rp-finalized-egress", name: "Finalized egress", version: "1.0.0", author: {name: "Test"}};
export function egress(ctx, req) {
  const input = req.body && req.body.input;
  if (Array.isArray(input) && input.length && input[0].type === "reasoning") {
    return {action: "reject", code: "finalized.seen", message: "Egress saw the finalized body"};
  }
  return {action: "continue"};
}`

func TestPrepareResponsesRequestEgressReadsTheFinalizedBody(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
	settings.PassThroughRequestEnabled = false
	require.NoError(t, i18n.Init())
	plugin, err := jsplugin.DefaultRegistry.Register(finalizedEgressPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"fe","name":"Finalized","plugin":"rp-finalized-egress","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	raw := `{"model":"deepseek-flash","reasoning":{"effort":"high"},"input":[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"}]}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "deepseek-flash")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeDeepSeek)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://api.deepseek.com")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
	_, _, apiErr := requestplugin.Ingress(c, types.RelayFormatOpenAIResponses)
	require.Nil(t, apiErr)
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal([]byte(raw), &req))
	info := relaycommon.GenRelayInfoResponses(c, &req)
	_, _, closer, apiErr := PrepareResponsesRequest(c, info, &req)
	if closer != nil {
		t.Cleanup(func() { _ = closer.Close() })
	}
	require.NotNil(t, apiErr, "egress must read the reasoning item the finalizer added")
	assert.Equal(t, types.ErrorCodeRequestRejected, apiErr.GetErrorCode())
}

func TestPassThroughEffortCapsOnNativeProtocols(t *testing.T) {
	for _, tc := range []struct {
		path, effort string
		format       types.RelayFormat
	}{
		{"/v1/responses", "reasoning.effort", types.RelayFormatOpenAIResponses},
		{"/v1/chat/completions", "reasoning_effort", types.RelayFormatOpenAI},
		{"/v1/messages", "output_config.effort", types.RelayFormatClaude},
	} {
		for _, requested := range []string{"max", "high", "none", ""} {
			t.Run(tc.path+"/"+requested, func(t *testing.T) {
				raw := []byte(`{"model":"test","extension": {"nested":1}}`)
				var err error
				if requested != "" {
					raw, err = ojson.SetBytes(raw, tc.effort, requested)
					require.NoError(t, err)
				}
				var req dto.Request
				switch tc.format {
				case types.RelayFormatOpenAIResponses:
					req = &dto.OpenAIResponsesRequest{}
				case types.RelayFormatOpenAI:
					req = &dto.GeneralOpenAIRequest{}
				default:
					req = &dto.ClaudeRequest{}
				}
				require.NoError(t, common.Unmarshal(raw, req))
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest("POST", tc.path, bytes.NewReader(raw))
				c.Request.Header.Set("Content-Type", "application/json")
				info := &relaycommon.RelayInfo{Request: req, RelayFormat: tc.format, ChannelMeta: &relaycommon.ChannelMeta{MaxReasoningEffort: "xhigh"}}
				require.NoError(t, applyReasoningCap(info, req))
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				defer storage.Close()
				r, closer, apiErr := passThroughBody(c, info, storage)
				require.Nil(t, apiErr)
				defer closer.Close()
				wire, err := io.ReadAll(r)
				require.NoError(t, err)
				if requested == "max" {
					assert.Equal(t, "xhigh", gjson.GetBytes(wire, tc.effort).String())
					assert.Contains(t, string(wire), `"extension": {"nested":1}`)
				} else {
					assert.Equal(t, raw, wire)
				}
			})
		}
	}
}

func TestPassThroughStrippedTierSettlement(t *testing.T) {
	const expr = `param("service_tier") == "priority" ? tier("fast", p * 8) : tier("standard", p)`
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(k, v string) error { saved[k] = v; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	prices, err := common.Marshal(map[string]string{"tier-policy-test": expr})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":         `{"tier-policy-test":"tiered_expr"}`,
		"billing_setting.billing_expr":         string(prices),
		"group_ratio_setting.group_ratio":      `{"default":1}`,
		"quota_setting.pre_consume_multiplier": "1",
	}))
	raw := []byte(`  {"service\u005ftier":"priority", "model":"test","service_tier":"priority","nested":{"service_tier":"keep"},"service\u005ftier":"priority"} `)
	for _, contentType := range []string{"application/json", "multipart/form-data"} {
		t.Run(contentType, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(raw))
			c.Request.Header.Set("Content-Type", contentType)
			// Also exercise the bounded JSON-field lookup on disk-backed requests.
			if contentType == "multipart/form-data" {
				previous := common.GetDiskCacheConfig()
				common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, MaxSizeMB: 16, Path: t.TempDir()})
				t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
			}
			storage, err := common.GetBodyStorage(c)
			require.NoError(t, err)
			if contentType == "multipart/form-data" {
				require.True(t, storage.IsDisk())
			}
			defer common.CleanupBodyStorage(c)
			info := &relaycommon.RelayInfo{
				ChannelMeta:     &relaycommon.ChannelMeta{},
				OriginModelName: "tier-policy-test", UsingGroup: "default", UserGroup: "default",
				Billing: &recordedSettlement{},
			}
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{})
			_, err = helper.ModelPriceHelper(c, info, 100, &types.TokenCountMeta{})
			require.NoError(t, err)
			require.Equal(t, "standard", info.TieredBillingSnapshot.EstimatedTier)
			for _, allow := range []bool{false, true, false} {
				info.ChannelOtherSettings.AllowServiceTier = allow
				common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, info.ChannelOtherSettings)
				require.Nil(t, service.PrepareTieredBillingForSelectedGroup(c, info))
				body, closer, apiErr := passThroughBody(c, info, storage)
				require.Nil(t, apiErr)
				wire, err := io.ReadAll(body)
				require.NoError(t, err)
				require.NoError(t, closer.Close())
				ok, quota, result := service.TryTieredSettle(info, billingexpr.TokenParams{P: 100})
				require.True(t, ok)
				require.NotNil(t, result)
				if allow {
					assert.Equal(t, raw, wire)
					assert.Equal(t, "fast", info.TieredBillingSnapshot.EstimatedTier)
					assert.Equal(t, 400, quota)
					assert.Equal(t, quota, info.TieredBillingSnapshot.EstimatedQuotaAfterGroup)
				} else {
					assert.JSONEq(t, `{"model":"test","nested":{"service_tier":"keep"}}`, string(wire))
					assert.NotContains(t, string(wire), `service\u005ftier`)
					assert.Equal(t, "standard", result.MatchedTier)
					assert.Equal(t, "standard", info.TieredBillingSnapshot.EstimatedTier)
					assert.Equal(t, 50, quota)
					assert.Equal(t, quota, info.TieredBillingSnapshot.EstimatedQuotaAfterGroup)
				}
			}
		})
	}
}

func TestPassThroughMultipartStripsTierPreservingFiles(t *testing.T) {
	var raw bytes.Buffer
	writer := multipart.NewWriter(&raw)
	require.NoError(t, writer.WriteField("service_tier", "priority"))
	require.NoError(t, writer.WriteField("model", "test"))
	file, err := writer.CreateFormFile("service_tier", "tier.bin")
	require.NoError(t, err)
	_, err = file.Write([]byte{0, 255, 1})
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/images/edits", &raw)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	defer common.CleanupBodyStorage(c)
	body, closer, apiErr := passThroughBody(c, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, storage)
	require.Nil(t, apiErr)
	defer closer.Close()
	form, err := multipart.NewReader(body, writer.Boundary()).ReadForm(1024)
	require.NoError(t, err)
	defer form.RemoveAll()
	assert.Equal(t, map[string][]string{"model": {"test"}}, form.Value)
	require.Len(t, form.File["service_tier"], 1)
	f := form.File["service_tier"][0]
	assert.Equal(t, "tier.bin", f.Filename)
	r, err := f.Open()
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 255, 1}, data)
}

func TestStripResponsesEncryptedContent(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rawWithReasoning := `{
		"model": "gpt-6-sol",
		"stream": true,
		"prompt_cache_key": "sess-123",
		"input": [
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "hello"}]},
			{"type": "reasoning", "id": "rs_00e630d480", "summary": [{"type": "summary_text", "text": "thought"}], "encrypted_content": "gAAAAAB_foreign_blob"},
			{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "exec_command", "arguments": "{}"},
			{"type": "function_call_output", "call_id": "call_1", "output": "ok"},
			{"type": "reasoning", "id": "rs_bare_without_enc", "summary": []},
			{"type": "compaction", "id": "cmp_1", "encrypted_content": "gAAAA_compaction_keep"},
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "continue"}]}
		]
	}`

	t.Run("passthrough strips reasoning encrypted_content only when strip flag is active without fallback", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(rawWithReasoning))
		c.Request.Header.Set("Content-Type", "application/json")
		t.Cleanup(func() { common.CleanupBodyStorage(c) })

		assert.True(t, HasStrippableResponsesEncryptedContent(c))

		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAIResponses,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true},
			},
		}

		// Strip retry active (same channel): drops both rs_ reasoning items, preserves message/function_call/compaction.
		common.SetContextKey(c, constant.ContextKeyStripEncryptedContent, true)
		body, closer, apiErr := passThroughBody(c, info, storage)
		require.Nil(t, apiErr)
		wire, err := io.ReadAll(body)
		require.NoError(t, err)
		require.NoError(t, closer.Close())

		assert.Equal(t, "sess-123", gjson.GetBytes(wire, "prompt_cache_key").String())
		assert.Equal(t, int64(5), gjson.GetBytes(wire, "input.#").Int())
		assert.Equal(t, "message", gjson.GetBytes(wire, "input.0.type").String())
		assert.Equal(t, "function_call", gjson.GetBytes(wire, "input.1.type").String())
		assert.Equal(t, "function_call_output", gjson.GetBytes(wire, "input.2.type").String())
		assert.Equal(t, "compaction", gjson.GetBytes(wire, "input.3.type").String())
		assert.Equal(t, "message", gjson.GetBytes(wire, "input.4.type").String())

		// Fallback active (alternate channel): preserves untouched original body so alternate provider can verify compaction/reasoning.
		common.SetContextKey(c, constant.ContextKeyEncryptedContentFallback, true)
		body2, closer2, apiErr := passThroughBody(c, info, storage)
		require.Nil(t, apiErr)
		wire2, err := io.ReadAll(body2)
		require.NoError(t, err)
		require.NoError(t, closer2.Close())
		assert.Equal(t, int64(7), gjson.GetBytes(wire2, "input.#").Int())
		assert.Equal(t, "reasoning", gjson.GetBytes(wire2, "input.1.type").String())
	})

	t.Run("HasStrippableResponsesEncryptedContent is false when only compaction exists", func(t *testing.T) {
		rawCompactionOnly := `{"model":"gpt-6-sol","input":[{"type":"compaction","id":"cmp_1","encrypted_content":"gAAAA"},{"type":"message","role":"user","content":"hi"}]}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(rawCompactionOnly))
		c.Request.Header.Set("Content-Type", "application/json")
		t.Cleanup(func() { common.CleanupBodyStorage(c) })
		assert.False(t, HasStrippableResponsesEncryptedContent(c))
	})
}
