package executor

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/shinmentakezo07/shinway/v7/internal/runtime/executor/helps"
	"github.com/shinmentakezo07/shinway/v7/internal/thinking"
	"github.com/shinmentakezo07/shinway/v7/internal/util"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	sdktranslator "github.com/shinmentakezo07/shinway/v7/sdk/translator"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

// shouldUseZenFreePath reports whether the request targets a Zen free model on
// the hosted OpenCode upstream, which requires the agent-shaped v2 request and
// Bun client fingerprint.
func (e *ZenExecutor) shouldUseZenFreePath(auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) bool {
	if opts.Alt == "responses/compact" {
		return false
	}
	if !zenIsFreeModel(thinking.ParseSuffix(req.Model).ModelName) {
		return false
	}
	baseURL, _ := e.inner.resolveCredentials(auth)
	return strings.Contains(strings.ToLower(baseURL), "opencode.ai")
}

func (e *ZenExecutor) prepareZenFreeRequest(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options, stream bool) (shaped []byte, shape *zenFreeShape, endpoint string, httpReq *http.Request, err error) {
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	baseURL, apiKey := e.inner.resolveCredentials(auth)
	if baseURL == "" {
		return nil, nil, "", nil, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}
	from := opts.SourceFormat
	to := sdktranslator.FromString("openai")
	originalPayloadSource := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayloadSource = opts.OriginalRequest
	}
	isCompat := helps.APIKeyModelIsCompat(req)
	originalTranslated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, from, to, baseModel, originalPayloadSource, stream, isCompat)
	translated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, from, to, baseModel, req.Payload, stream, isCompat)
	if e.inner.translateHook != nil {
		translated = e.inner.translateHook(translated, req.Model)
	}
	requestedModel := helps.PayloadRequestedModel(opts, req.Model)
	requestPath := helps.PayloadRequestPath(opts)
	translated = helps.ApplyPayloadConfigWithRequest(e.cfg, baseModel, to.String(), from.String(), "", translated, originalTranslated, requestedModel, requestPath, opts.Headers)

	shaped, shape, errShape := zenShapeFreeRequest(translated, baseModel)
	if errShape != nil {
		return nil, nil, "", nil, errShape
	}
	endpoint = zenFreeEndpoint(baseURL)
	httpReq, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(shaped))
	if err != nil {
		return nil, nil, "", nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	identity := zenIdentityFromContext(ctx)
	session, child, project := zenFreeIdentity(identity, shaped)
	zenApplyV2Headers(httpReq, session, child, project)
	e.inner.applyHeaderDefaults(httpReq)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(httpReq, attrs)
	return shaped, shape, endpoint, httpReq, nil
}

// sendZenFreeRequest sends one free-model request, retrying once on HTTP 429
// through the other address family with a fresh project id. The first attempt
// prefers IPv6 so a WARP exit presents a fresh egress address.
func (e *ZenExecutor) sendZenFreeRequest(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options, stream bool, reporter *helps.UsageReporter) (*http.Response, []byte, *zenFreeShape, string, error) {
	proxyURL := zenEffectiveProxyURL(auth, e.cfg)
	exits := zenWarpExitProxyURLs(proxyURL, e.zenWarpPoolSize())
	var lastStatusErr error
	var lastErr error
	for pass := 0; pass < 2; pass++ {
		preferIPv6 := pass == 0
		for _, exit := range exits {
			shaped, shape, endpoint, httpReq, errPrepare := e.prepareZenFreeRequest(ctx, auth, req, opts, stream)
			if errPrepare != nil {
				return nil, nil, nil, "", errPrepare
			}
			var authID, authLabel, authType, authValue string
			if auth != nil {
				authID = auth.ID
				authLabel = auth.Label
				authType, authValue = auth.AccountInfo()
			}
			helps.RecordAPIRequest(ctx, e.cfg, helps.UpstreamRequestLog{
				URL:       endpoint,
				Method:    http.MethodPost,
				Headers:   httpReq.Header.Clone(),
				Body:      shaped,
				Provider:  e.Identifier(),
				AuthID:    authID,
				AuthLabel: authLabel,
				AuthType:  authType,
				AuthValue: authValue,
			})
			client, errClient := e.zenFreeHTTPClientForProxy(exit, preferIPv6)
			if errClient != nil {
				lastErr = errClient
				continue
			}
			client = reporter.TrackHTTPClient(client)
			httpResp, errDo := client.Do(httpReq)
			if errDo != nil {
				helps.RecordAPIResponseError(ctx, e.cfg, errDo)
				lastErr = errDo
				continue
			}
			if httpResp.StatusCode == http.StatusTooManyRequests || httpResp.StatusCode >= 500 {
				body, _ := io.ReadAll(io.LimitReader(httpResp.Body, 4096))
				if errClose := httpResp.Body.Close(); errClose != nil {
					log.Errorf("zen free executor: close retry response body error: %v", errClose)
				}
				lastStatusErr = statusErr{code: httpResp.StatusCode, msg: string(body)}
				continue
			}
			return httpResp, shaped, shape, endpoint, nil
		}
	}
	if lastStatusErr != nil {
		return nil, nil, nil, "", lastStatusErr
	}
	if lastErr != nil {
		return nil, nil, nil, "", lastErr
	}
	return nil, nil, nil, "", statusErr{code: http.StatusTooManyRequests, msg: "zen: free usage limit reached"}
}

func (e *ZenExecutor) executeZenFree(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (resp shinwayexecutor.Response, err error) {
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	httpResp, shaped, shape, endpoint, errSend := e.sendZenFreeRequest(ctx, auth, req, opts, opts.Stream, reporter)
	if errSend != nil {
		return resp, errSend
	}
	_ = endpoint
	reporter.SetTranslatedReasoningEffort(shaped, "openai")
	defer func() {
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("zen free executor: close response body error: %v", errClose)
		}
	}()
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		body, _ := io.ReadAll(httpResp.Body)
		helps.AppendAPIResponseChunk(ctx, e.cfg, body)
		helps.LogWithRequestID(ctx).Debugf("zen free request error, status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), body))
		err = statusErr{code: httpResp.StatusCode, msg: string(body)}
		return resp, err
	}
	body, errRead := io.ReadAll(httpResp.Body)
	if errRead != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		return resp, errRead
	}
	helps.AppendAPIResponseChunk(ctx, e.cfg, body)
	collapsed, errCollapse := zenCollapseSSE(body)
	if errCollapse != nil {
		return resp, errCollapse
	}
	collapsed = shape.restoreResponseBody(collapsed)
	reporter.Publish(ctx, helps.ParseOpenAIUsage(collapsed))
	reporter.EnsurePublished(ctx)
	var param any
	responseFormat := shinwayexecutor.ResponseFormatOrSource(opts)
	out := sdktranslator.TranslateNonStream(ctx, sdktranslator.FromString("openai"), responseFormat, req.Model, opts.OriginalRequest, shaped, collapsed, &param)
	return shinwayexecutor.Response{Payload: out, Headers: httpResp.Header.Clone()}, nil
}

func (e *ZenExecutor) executeZenFreeStream(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (_ *shinwayexecutor.StreamResult, err error) {
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	httpResp, shaped, shape, _, errSend := e.sendZenFreeRequest(ctx, auth, req, opts, true, reporter)
	if errSend != nil {
		return nil, errSend
	}
	reporter.SetTranslatedReasoningEffort(shaped, "openai")
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		body, _ := io.ReadAll(httpResp.Body)
		helps.AppendAPIResponseChunk(ctx, e.cfg, body)
		helps.LogWithRequestID(ctx).Debugf("zen free request error, status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), body))
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("zen free executor: close response body error: %v", errClose)
		}
		return nil, statusErr{code: httpResp.StatusCode, msg: string(body)}
	}
	from := opts.SourceFormat
	to := sdktranslator.FromString("openai")
	responseFormat := shinwayexecutor.ResponseFormatOrSource(opts)
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	out := make(chan shinwayexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if errClose := httpResp.Body.Close(); errClose != nil {
				log.Errorf("zen free executor: close response body error: %v", errClose)
			}
		}()
		scanner := bufio.NewScanner(httpResp.Body)
		scanner.Buffer(nil, 52_428_800)
		claudeInputTokens := helps.NewClaudeInputTokenState(from, to, responseFormat, originalPayload)
		var param any
		var streamUsage helps.StreamUsageBuffer
		defer streamUsage.Publish(ctx, reporter)
		sawDataPayload := false
		for scanner.Scan() {
			line := scanner.Bytes()
			helps.AppendAPIResponseChunk(ctx, e.cfg, line)
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) == 0 || !bytes.HasPrefix(trimmed, []byte("data:")) {
				continue
			}
			payload := bytes.TrimSpace(trimmed[len("data:"):])
			if len(payload) == 0 {
				continue
			}
			sawDataPayload = true
			if bytes.Equal(payload, []byte("[DONE]")) {
				continue
			}
			restored := shape.rewriteStreamChunk(payload)
			restoredLine := append([]byte("data: "), restored...)
			streamUsage.ObserveOpenAIStream(restoredLine)
			root := gjson.ParseBytes(restored)
			if errNode := root.Get("error"); errNode.Exists() && errNode.Type != gjson.Null {
				msg := strings.TrimSpace(errNode.Get("message").String())
				if msg == "" {
					msg = strings.TrimSpace(errNode.Raw)
				}
				if msg == "" {
					msg = string(restored)
				}
				streamErr := statusErr{code: http.StatusBadGateway, msg: msg}
				helps.RecordAPIResponseError(ctx, e.cfg, streamErr)
				reporter.PublishFailure(ctx, streamErr)
				select {
				case out <- shinwayexecutor.StreamChunk{Err: streamErr}:
				case <-ctx.Done():
				}
				return
			}
			chunks := helps.TranslateStreamWithClaudeInputTokens(ctx, to, responseFormat, req.Model, opts.OriginalRequest, shaped, restoredLine, &param, claudeInputTokens)
			for i := range chunks {
				select {
				case out <- shinwayexecutor.StreamChunk{Payload: chunks[i]}:
				case <-ctx.Done():
					return
				}
			}
		}
		if errScan := scanner.Err(); errScan != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errScan)
			reporter.PublishFailure(ctx, errScan)
			select {
			case out <- shinwayexecutor.StreamChunk{Err: errScan}:
			case <-ctx.Done():
			}
		} else if !sawDataPayload {
			streamErr := statusErr{code: http.StatusBadGateway, msg: "zen free executor: upstream returned a non-SSE stream"}
			helps.RecordAPIResponseError(ctx, e.cfg, streamErr)
			reporter.PublishFailure(ctx, streamErr)
			select {
			case out <- shinwayexecutor.StreamChunk{Err: streamErr}:
			case <-ctx.Done():
			}
		} else {
			chunks := helps.TranslateStreamWithClaudeInputTokens(ctx, to, responseFormat, req.Model, opts.OriginalRequest, shaped, []byte("data: [DONE]"), &param, claudeInputTokens)
			for i := range chunks {
				select {
				case out <- shinwayexecutor.StreamChunk{Payload: chunks[i]}:
				case <-ctx.Done():
					return
				}
			}
		}
		streamUsage.Publish(ctx, reporter)
		reporter.EnsurePublished(ctx)
	}()
	return &shinwayexecutor.StreamResult{Headers: httpResp.Header.Clone(), Chunks: out}, nil
}
