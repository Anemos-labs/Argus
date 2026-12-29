// The fragment only identifies an ephemeral, same-origin browser channel.
// Drop it before navigation. The only destination is a fixed local endpoint
// which separately checks session, origin and ownership of the pending flow.
(() => {
  const id = location.hash.slice(1);
  history.replaceState(null,'','/auth/chatgpt');
  const proceed = document.getElementById('continue');
  const status = document.getElementById('status');
  let channel;
  function close() {
    clearTimeout(timeout);
    channel?.close();
    channel = undefined;
  }
  const timeout = setTimeout(() => {
    close();
    status.textContent = 'Continue only if you started sign-in in Argus Settings.';
    proceed.hidden = false;
  },2000);
  window.addEventListener('pagehide',close,{once:true});
  if (!/^[a-f0-9]{32}$/.test(id)) return;
  try {
    channel = new BroadcastChannel('argus-login-' + id);
    channel.onmessage = event => {
      if (!channel || event.data !== 'continue' || event.origin !== location.origin) return;
      close();
      location.replace('/api/providers/chatgpt/open');
    };
    channel.postMessage('ready');
  } catch {
    // A browser that blocks local messages keeps the manual confirmation.
  }
})();
