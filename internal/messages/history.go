package messages

func requestMessages(body []byte) (*value, error) {
	root, err := parseJSON(body)
	if err != nil {
		return nil, err
	}
	messages := root.get("messages")
	if !messages.is('[') {
		return nil, invalidRequest
	}
	return messages, nil
}

// Prefix hashes each complete message in order, including all cache, control
// and signed blocks. JSON key order, whitespace and string escapes are ignored.
func Prefix(body []byte) ([]string, error) {
	messages, err := requestMessages(body)
	if err != nil {
		return nil, err
	}
	prefix := make([]string, len(messages.items))
	for i, message := range messages.items {
		prefix[i], err = canonicalHash(body[message.start:message.end])
		if err != nil {
			return nil, err
		}
	}
	return prefix, nil
}

// Boundary returns the fingerprint of a signed on-demand compaction block
// in the first position. The caller must compare it against a stored response.
func Boundary(body []byte) (string, error) {
	messages, err := requestMessages(body)
	if err != nil {
		return "", err
	}
	var boundary *value
	for i, message := range messages.items {
		content := message.get("content")
		if !content.is('[') {
			continue
		}
		for j, block := range content.items {
			if block.get("type").text() != "compaction" {
				continue
			}
			role := message.get("role").text()
			if i != 0 || j != 0 || (role != "assistant" && role != "user") {
				return "", nil
			}
			boundary = block
		}
	}
	return signedBoundary(body, boundary)
}

func signedBoundary(body []byte, block *value) (string, error) {
	if block.get("type").text() != "compaction" || block.get("signature").text() == "" ||
		block.get("content").text() == "" {
		return "", nil
	}
	return canonicalHash(body[block.start:block.end])
}
