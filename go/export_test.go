package eidos

// UploadLinkAcceptedForTest reports whether UploadCertificate would accept link
// for c (nil) or refuse it with ErrInvalidArgument, without sending anything.
func UploadLinkAcceptedForTest(c *Client, link string) error {
	if _, ok := c.uploadToken(link); !ok {
		return invalid(errBadUploadLink)
	}
	return nil
}
