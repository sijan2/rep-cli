function repThreadControl(targets, roots, visible, enabled, name) {
  // Only top-document controls qualify. A matching label elsewhere (including
  // a reply composer, embedded post or iframe) is not a continuation.
  const trees = roots().filter(r => r === document || r.ownerDocument === document);
  const all = selector => trees.flatMap(r => [...r.querySelectorAll(selector)]);
  const usable = el => el && visible(el) && enabled(el);
  const partials = all('faceplate-partial[method="post"][src]');
  const times = all('article[data-testid="tweet"] a[href] time');
  const permalink = (time, id) => {
    const link = time.closest('a[href]');
    if (!link || !usable(link)) return null;
    const u = new URL(link.href);
    return u.origin === location.origin && u.pathname.split('/').slice(-2).join('/') === 'status/' + id ? link : null;
  };
  for (const [index, t] of targets.entries()) {
    const matches = [];
    if (t.kind === 'branch' || t.kind === 'top_level') {
      for (const p of partials) {
        if (p.closest('[slot="comment"],form,[contenteditable="true"]')) continue;
        const u = new URL(p.getAttribute('src'), document.baseURI);
        if (u.origin !== location.origin || u.pathname !== t.path ||
            !u.pathname.startsWith('/svc/shreddit/more-comments/')) continue;
        const cursor = p.querySelector(':scope > input[type="hidden"][name="cursor"]');
        if (!cursor || cursor.value !== t.cursor) continue;
        if (t.kind === 'branch') {
          if (p.closest('shreddit-comment')?.getAttribute('thingid') !== t.parent ||
              p.getAttribute('loading') !== 'action') continue;
          for (const b of p.querySelectorAll('button')) {
            if (usable(b) && !b.form && !b.closest('[slot="loading"]') &&
                b.querySelector('faceplate-tracker[noun="more_replies"]')) matches.push(b);
          }
        } else if (p.id === 'top-level-more-comments-partial' && p.matches('[loading="lazy"][tabindex]') && usable(p)) {
          matches.push(p);
        }
      }
    } else if (t.kind === 'bottom') {
      const link = times.length && permalink(times[times.length - 1], t.parent);
      if (link) matches.push(link);
    } else if ((t.kind === 'show_more' || t.kind === 'show_more_threads') &&
               /^show (?:more )?(?:replies|threads)$/i.test(t.label)) {
      for (const time of times) {
        if (!permalink(time, t.parent)) continue;
        const cell = time.closest('[data-testid="cellInnerDiv"]');
        for (const b of cell?.querySelectorAll('button,[role="button"]') || []) {
          if (!b.closest('article,form,a') && usable(b) && name(b) === t.label) matches.push(b);
        }
      }
    }
    if (matches.length === 1) return {el:matches[0], index};
  }
  return null;
}
