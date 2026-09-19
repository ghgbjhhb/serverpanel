package master

import "errors"

var errOffline = errors.New("agent offline")
var errWebhookBlocked = errors.New("webhook url blocked (public http/https only)")
