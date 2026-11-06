(() => {
  window.__termSockets = [];
  window.__termSends = [];
  class MockWebSocket {
    static CONNECTING = 0;
    static OPEN = 1;
    static CLOSING = 2;
    static CLOSED = 3;
    constructor(url) {
      this.url = url;
      this.serverId = decodeURIComponent((/\/ws\/terminal\/([^?]+)/.exec(url) || [])[1] || "");
      this.readyState = MockWebSocket.CONNECTING;
      window.__termSockets.push(this);
      setTimeout(() => {
        if (this.readyState !== MockWebSocket.CONNECTING) return;
        this.readyState = MockWebSocket.OPEN;
        this.onopen?.({ type: "open" });
      }, this.serverId === "mock-0" ? 2600 : 140);
    }
    send(input) {
      if (this.readyState !== MockWebSocket.OPEN) throw Error("socket not open");
      window.__termSends.push({ serverId: this.serverId, data: JSON.parse(input) });
    }
    close() {
      if (this.readyState === MockWebSocket.CLOSED) return;
      this.readyState = MockWebSocket.CLOSED;
      this.onclose?.({ type: "close" });
    }
  }
  window.WebSocket = MockWebSocket;
})();
