<script>
  export let connector = '';
  export let mangaId = '';
  export let chapterId = '';
  export let title = '';
  export let size = 'row';

  let failed = false;
  let loaded = false;
  let hovering = false;
  let previewStyle = '';

  $: query = new URLSearchParams({ connector, mangaId });
  $: if (chapterId) query.set('chapterId', chapterId);
  $: imageURL = `/api/manga/cover?${query}`;

  function placePreview(event) {
    const rect = event.currentTarget.getBoundingClientRect();
    const width = Math.min(260, window.innerWidth - 24);
    const height = Math.min(380, window.innerHeight - 24);
    let left = rect.right + 10;
    if (left + width > window.innerWidth - 8) left = rect.left - width - 10;
    let top = rect.top;
    if (top + height > window.innerHeight - 8) top = window.innerHeight - height - 8;
    top = Math.max(8, top);
    previewStyle = `left:${Math.max(8, left)}px;top:${top}px`;
  }

  function showPreview(event) {
    hovering = true;
    placePreview(event);
  }

  function hidePreview() {
    hovering = false;
  }
</script>

<button
  type="button"
  class="coverThumbnail coverThumbnail--{size}"
  aria-label={title ? `Cover preview: ${title}` : 'Cover preview'}
  title={title}
  on:mouseenter={showPreview}
  on:mousemove={placePreview}
  on:mouseleave={hidePreview}
  on:focus={showPreview}
  on:blur={hidePreview}
>
  {#if failed}
    <span class="coverMissing" aria-hidden="true">▧</span>
  {:else}
    <img src={imageURL} alt="" loading="lazy" decoding="async" on:load={() => { loaded = true; }} on:error={() => { failed = true; hovering = false; }} />
  {/if}
  {#if loaded && hovering && !failed}
    <span class="coverHoverPreview" style={previewStyle} aria-hidden="true"><img src={imageURL} alt="" /></span>
  {/if}
</button>
