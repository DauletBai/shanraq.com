// Subscribe to a same-origin Shanraq channel. The application owns snapshot
// recovery on reset and decides whether a failed write can be retried.
export function connect(path, {transport = 'sse', after = '', onEvent, onState = () => {}}) {
  const url = new URL(path, location.href);
  if (url.origin !== location.origin || !['sse', 'ws'].includes(transport)) {
    throw new TypeError('Expected a same-origin endpoint and sse or ws');
  }
  const ws = transport === 'ws';
  if (ws) url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
  let source, timer, attempts = 0, stopped = false;
  function open() {
    if (stopped) return;
    if (after) url.searchParams.set('after', after);
    onState('connecting');
    const peer = ws ? new WebSocket(url) : new EventSource(url);
    source = peer;
    peer.onmessage = event => {
      if (source !== peer || stopped) return;
      const message = JSON.parse(event.data);
      if (message.type === 'ready' || message.type === 'reset') {
        attempts = 0;
        onState('connected');
      }
      onEvent(message);
      after = message.id;
    };
    const retry = event => {
      if (source !== peer || stopped) return;
      source = null;
      peer.close();
      if (ws && [1000, 1003, 1008, 1009].includes(event.code)) {
        stopped = true;
        onState('closed');
        return;
      }
      onState('reconnecting');
      const delay = Math.min(15000, 500 * 2 ** Math.min(attempts++, 5));
      timer = setTimeout(open, delay * (0.75 + Math.random() * 0.25));
    };
    if (ws) peer.onclose = retry;
    else peer.onerror = retry;
  }
  open();
  return {
    send(value) {
      if (!ws || source?.readyState !== WebSocket.OPEN) throw Error('WebSocket is offline');
      source.send(JSON.stringify(value));
    },
    close() {
      stopped = true;
      clearTimeout(timer);
      source?.close();
      source = null;
      onState('closed');
    }
  };
}
