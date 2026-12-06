<script>
  import { bookmarkViewHref } from '../lib/bookmark-state.js';

  export let active = 'overview';

  const links = [
    { id: 'overview', href: '/', label: 'Overview' },
    { id: 'bookmarks', href: bookmarkViewHref(window.localStorage, window.sessionStorage), label: 'Bookmarks' },
    { id: 'settings', href: '/settings.html', label: 'Settings' },
  ];
</script>

<header class="topbar">
  <a class="brand" href="/" aria-label="HakuNeko Go overview">
    <span class="brandMark">H</span>
    <span>HakuNeko <b>Go</b></span>
  </a>
  <nav aria-label="Main navigation">
    {#each links as link}
      <a class:active={active === link.id} href={link.href}>{link.label}</a>
    {/each}
  </nav>
  <span class="localBadge"><span></span> Local library</span>
</header>
