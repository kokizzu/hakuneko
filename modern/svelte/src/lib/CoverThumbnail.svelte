<script>
  export let connector = '';
  export let mangaId = '';
  export let chapterId = '';
  export let titleKey = '';
  export let title = '';
  export let size = 'row';
  export let href = '';
  export let cacheVersion = 4;

  let failed = false;
  let loaded = false;
  let hovering = false;
  let previewStyle = '';

  $: imageURL = (() => {
    const query = new URLSearchParams({ connector, mangaId, v: String(cacheVersion) });
    if (chapterId) query.set('chapterId', chapterId);
    if (titleKey) query.set('titleKey', titleKey);
    return `/api/manga/cover?${query}`;
  })();
  $: if (imageURL) {
    failed = false;
    loaded = false;
    hovering = false;
    previewStyle = '';
  }

  function placePreview(event) {
    const rect = event.currentTarget.getBoundingClientRect();
    const image = event.currentTarget.querySelector(':scope > img');
    const naturalWidth = image?.naturalWidth || rect.width;
    const naturalHeight = image?.naturalHeight || rect.height;
    const maxImageWidth = Math.min(window.innerWidth * 0.8, window.innerWidth - 40);
    const maxImageHeight = Math.min(window.innerHeight * 0.8, window.innerHeight - 40);
    const scale = Math.min(1, maxImageWidth / naturalWidth, maxImageHeight / naturalHeight);
    const width = naturalWidth * scale + 8;
    const height = naturalHeight * scale + 8;
    let left = rect.right + 10;
    if (left + width > window.innerWidth - 8) left = rect.left - width - 10;
    let top = rect.top;
    if (top + height > window.innerHeight - 8) top = window.innerHeight - height - 8;
    top = Math.max(8, top);
    left = Math.max(8, Math.min(left, window.innerWidth - width - 8));
    top = Math.max(8, Math.min(top, window.innerHeight - height - 8));
    previewStyle = `left:${left}px;top:${top}px`;
  }

  function showPreview(event) {
    hovering = true;
    placePreview(event);
  }

  function hidePreview() {
    hovering = false;
  }

  function handleImageLoad(event) {
    if (event.currentTarget.dataset.coverSrc !== imageURL) return;
    loaded = true;
  }

  function handleImageError(event) {
    if (event.currentTarget.dataset.coverSrc !== imageURL) return;
    failed = true;
    hovering = false;
  }
</script>

<svelte:element
  this={href ? 'a' : 'button'}
  href={href || undefined}
  type={href ? undefined : 'button'}
  role={href ? 'link' : 'button'}
  class:coverLink={Boolean(href)}
  class="coverThumbnail coverThumbnail--{size}"
  data-cover-src={imageURL}
  aria-label={title ? `${href ? 'Open' : 'Cover preview'}: ${title}` : href ? 'Open manga' : 'Cover preview'}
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
    {#key imageURL}
      <img data-cover-src={imageURL} src={imageURL} alt="" loading="lazy" decoding="async" on:load={handleImageLoad} on:error={handleImageError} />
    {/key}
  {/if}
  {#if loaded && hovering && !failed}
    <span class="coverHoverPreview" style={previewStyle} aria-hidden="true"><img src={imageURL} alt="" /></span>
  {/if}
</svelte:element>
