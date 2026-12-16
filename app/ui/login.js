const { invoke } = window.__TAURI__.core;
const $ = (id) => document.getElementById(id);

$('form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  if ($('submit').disabled) return;
  $('error').hidden = true;
  $('submit').disabled = true;
  $('submit').textContent = 'Logging in…';
  try {
    await invoke('login', { email: $('email').value, password: $('password').value, keep: $('keep').checked });
  } catch (e) {
    $('error').textContent = String(e);
    $('error').hidden = false;
    $('password').select();
  } finally {
    $('submit').disabled = false;
    $('submit').textContent = 'Log in';
  }
});

invoke('start').then((s) => {
  $('email').value = s.lastEmail;
  (s.lastEmail ? $('password') : $('email')).focus();
});
