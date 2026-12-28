// Before the first paint: the window opens with the colors it had the last time.
(function () {
  try {
    var last = JSON.parse(localStorage.getItem('vholta.look')), root = document.documentElement;
    for (var k in last.data) root.dataset[k] = last.data[k];
    if (window.VholtaPhone || root.dataset.look === 'modern') root.dataset.look = 'vholta';
    root.style.cssText = last.css;
  } catch (e) { /* the first time there is nothing */ }
})();
