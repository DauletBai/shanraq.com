// Use from a secure page on the same origin. Each message replaces the
// complete view, so reconnecting does not require replaying past deltas.
export function watchDeployments(onSnapshot) {
  let stopped = false;
  let retry;
  let socket;
  let failures = 0;

  function connect() {
    if (stopped) return;
    socket = new WebSocket(`wss://${location.host}/ws`);
    socket.onmessage = ({ data }) => {
      if (stopped) return;
      const snapshot = JSON.parse(data);
      failures = 0;
      onSnapshot(snapshot);
    };
    socket.onclose = ({ code }) => {
      if (stopped || [1000, 1002, 1003, 1007, 1008, 1009].includes(code)) return;
      // Browsers hide the status of a rejected upgrade. Bound retries even
      // when a rejected handshake looks like a network failure (1006).
      if (failures >= 8) return;
      const delay = Math.min(30000, 500 * 2 ** failures++);
      retry = setTimeout(connect, delay * (0.5 + Math.random() * 0.5));
    };
  }

  connect();
  return () => {
    stopped = true;
    clearTimeout(retry);
    socket.close(1000);
  };
}
