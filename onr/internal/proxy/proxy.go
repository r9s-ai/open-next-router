package proxy

import "github.com/gin-gonic/gin"

// ProxyJSON builds a proxy context for the request, performs the upstream HTTP call,
// and writes the response back to gc (streaming or buffered depending on the upstream response).
// c must be non-nil with HTTP, Registry, and other required fields populated.
// gc must be non-nil with a non-nil Request. provider and api must be non-empty.
// key fields are TrimSpace'd internally; raw values are accepted.
func (c *Client) ProxyJSON(
	gc *gin.Context,
	provider string,
	key ProviderKey,
	api string,
	stream bool,
) (*Result, error) {
	bctx, err := c.buildProxyCtx(gc, provider, key, api, stream)
	if err != nil {
		return nil, err
	}
	start := bctx.start
	pf := bctx.pf
	m := bctx.meta
	model := bctx.model
	reqBody := bctx.reqBody
	respDir := bctx.respDir

	resp, cancelUpstream, err := c.doUpstreamRequest(gc, provider, &pf, m, reqBody, bctx.reqContentType)
	if err != nil {
		return nil, err
	}
	defer cancelUpstream()
	defer func() {
		_ = resp.Body.Close()
	}()

	// If upstream returns SSE, treat it as streaming regardless of client "stream" flag.
	effectiveStream := isEffectiveStream(stream, resp, respDir)

	if !effectiveStream {
		return c.handleNonStreamResponse(gc, provider, key, api, stream, start, pf, m, model, reqBody, respDir, resp)
	}
	return c.handleStreamResponse(gc, provider, key, api, start, pf, m, model, reqBody, respDir, resp)
}
