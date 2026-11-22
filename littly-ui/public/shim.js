/* Route the v1 console contract to its authenticated Go compatibility API. */
(function () {
  const nativeFetch = window.fetch.bind(window)
  const nativeEventSource = window.EventSource
  function target(url) {
    const u = new URL(url, window.location.origin)
    if (u.origin !== window.location.origin || !u.pathname.startsWith('/api/')) return null
    if (u.pathname === '/api/auth/session') u.pathname = '/littly/api/auth/status'
    else if (u.pathname === '/api/auth/login' || u.pathname === '/api/auth/logout') u.pathname = '/littly/api/auth/' + u.pathname.split('/').pop()
    else if (u.pathname.startsWith('/api/wechat/')) {
      const routes = { '/api/wechat/qr': '/qr/start', '/api/wechat/logout': '/logout', '/api/wechat/status': '/status', '/api/wechat/friend-qr': '/friend-qr' }
      const mapped = routes[u.pathname]
      if (mapped) u.pathname = '/littly/api/wechat' + mapped
      else if (u.pathname.startsWith('/api/wechat/qr/')) {
        const id = decodeURIComponent(u.pathname.slice('/api/wechat/qr/'.length))
        u.pathname = '/littly/api/wechat/qr/status'
        u.searchParams.set('session', id)
      } else u.pathname = '/littly/api/console/' + u.pathname.slice('/api/'.length)
    }
    else u.pathname = '/littly/api/console/' + u.pathname.slice('/api/'.length)
    return u.href
  }
  window.fetch = function (input, init) {
    const mapped = target(typeof input === 'string' || input instanceof URL ? String(input) : input.url)
    if (!mapped) return nativeFetch(input, init)
    // Constructing from Request preserves method, headers, multipart body,
    // credentials and AbortSignal; no JSON conversion or success synthesis.
    if (input instanceof Request) return nativeFetch(new Request(mapped, input), init)
    return nativeFetch(mapped, init)
  }
  window.EventSource = function (url, options) {
    return new nativeEventSource(target(String(url)) || url, options)
  }
  window.EventSource.prototype = nativeEventSource.prototype
  for (const key of ['CONNECTING', 'OPEN', 'CLOSED']) window.EventSource[key] = nativeEventSource[key]
})()
