package client

// OuraStatus reports stored configuration, without contacting Oura.
type OuraStatus struct {
	Configured bool
	Authorized bool
}

func (c *Client) OuraStatus() (OuraStatus, error) {
	var status OuraStatus
	return status, c.json("GET", "/api/oura", nil, &status)
}

func (c *Client) ConfigureOura(id, secret, callback string) error {
	return c.json("PUT", "/api/oura", map[string]string{
		"client_id": id, "client_secret": secret, "redirect_uri": callback,
	}, nil)
}

func (c *Client) OuraAuthorizeURL() (string, error) {
	var reply struct{ URL string }
	return reply.URL, c.json("GET", "/api/oura/authorize-url", nil, &reply)
}

func (c *Client) ExchangeOura(code, state string) error {
	return c.json("POST", "/api/oura/exchange", map[string]string{"code": code, "state": state}, nil)
}
