export default {
  'setting.action': 'Actions',
  'setting.action.edit': 'Edit',
  'setting.action.add': 'Add',
  'setting.action.close': 'Close',
  'setting.action.cancel': 'Cancel',
  'setting.action.submit': 'Submit',
  'setting.action.view': 'View',
  'setting.system.upload-success': 'Upload complete',
  'setting.system.confirm-delete-ico':
    'Are you sure you want to delete the favicon?',
  'setting.system.submitting': 'Submitting',
  'setting.system.submit-success': 'Submitted successfully',
  'setting.system.template-type': 'Website type',
  'setting.system.template-type.pc-m': 'PC + Mobile',
  'setting.system.template-type.code': 'Code adaptation',
  'setting.system.template-type.auto': 'Responsive',
  'setting.system.site-name': 'Website name',
  'setting.system.site-name-description':
    'This name is appended to the end of page titles',
  'setting.system.site-name-error': 'Please enter the website name!',
  'setting.system.base-url': 'Website URL',
  'setting.system.base-url-description':
    'The PC access URL of this website, e.g. https://www.anqicms.com. It is used to generate absolute URLs site-wide',
  'setting.system.base-url-error': 'Please enter the website homepage URL!',
  'setting.system.front-url': 'Frontend URL',
  'setting.system.front-url-description':
    'The frontend access URL of this website, e.g. https://www.anqicms.com. Required if the site is decoupled (e.g., the frontend is Next.js) and uses a separate domain.',
  'setting.system.mobile-url': 'Mobile URL',
  'setting.system.mobile-url-description':
    'The mobile access URL of this website, e.g. https://m.anqicms.com. Required when the website type is PC + Mobile.',
  'setting.system.site-logo': 'Website Logo',
  'setting.system.site-logo-description':
    'The Logo is displayed in the page header',
  'setting.system.delete': 'Delete',
  'setting.system.upload': 'Upload',
  'setting.system.site-ico': 'Site icon',
  'setting.system.site-ico-description':
    'Generates favicon.ico and uploads it to the public directory',
  'setting.system.site-icp': 'ICP filing number',
  'setting.system.site-icp-description-before': 'ICP filing lookup address: ',
  'setting.system.site-icp-description-after':
    ', only the main ICP filing number is required. Leave blank if you have none.',
  'setting.system.site-copyright': 'Copyright notice',
  'setting.system.site-copyright-placeholder':
    'The copyright notice is displayed in the page footer',
  'setting.system.site-copyright-description': 'HTML tags are supported here',
  'setting.system.language': 'Default language pack',
  'setting.system.language-description':
    'Built-in frontend text is displayed according to the selected language pack',
  'setting.system.timezone': 'Timezone',
  'setting.system.timezone-description':
    'Timezone used for publish times, scheduled tasks, statistics dates, etc. Changes take effect globally immediately',
  'setting.system.admin-url': 'Admin panel URL',
  'setting.system.admin-url-placeholder':
    'A domain starting with http or https',
  'setting.system.admin-url-description-before':
    'You can assign a separate domain to the admin panel for extra security, e.g. https://admin.anqicms.com',
  'setting.system.admin-url-description-after':
    'Before setting this, resolve and bind the domain first; otherwise the admin panel will be inaccessible.',
  'setting.system.admin-url-description-notice': 'Note: ',
  'setting.system.admin-url-description-notice-value':
    "Do not use this site's own domain!",
  'setting.system.site-close': 'Website status',
  'setting.system.site-close-description': 'Whether the site is closed',
  'setting.system.normal': 'Normal',
  'setting.system.close': 'Closed',
  'setting.system.spider': 'Crawlers only',
  'setting.system.site-close-tips': 'Site closure message',
  'setting.system.site-close-tips-description':
    'Displayed after the site is closed. HTML tags are supported',
  'setting.system.spider-visible': 'Search engine / AI visibility',
  'setting.system.spider-visible-description':
    'If set to invisible, crawlers of every category are blocked with 403, including search engines and user-triggered fetchers such as ChatGPT-User whose UA has no "bot" keyword. To block a single category, use the category switches below.',
  'setting.system.visible': 'Visible',
  'setting.system.ban-spider': 'Block crawlers',
  'setting.system.spider-ban-kinds': 'Block crawlers by category',
  'setting.system.spider-ban-kinds-description':
    'Blocked crawlers receive 403 and are also written into the generated robots.txt. Blocking the search category gives up search indexing and AI citation traffic; blocking only the training category does not affect indexing.',
  'setting.system.spider-ban.search':
    'Search engines and AI retrieval: Googlebot, Bingbot, Baiduspider, OAI-SearchBot, Claude-SearchBot, PerplexityBot',
  'setting.system.spider-ban.train':
    'AI training: GPTBot, ClaudeBot, CCBot, Google-Extended, Applebot-Extended, meta-externalagent, Amazonbot',
  'setting.system.spider-ban.user':
    'User-triggered fetchers: ChatGPT-User, Claude-User, Perplexity-User, MistralAI-User, DuckAssistBot',
  'setting.system.spider-ban.other':
    'Unrecognized crawlers: UA contains spider/bot but the source cannot be identified',
  'setting.system.diy-params': 'Custom parameters',
  'setting.system.add-param': 'Add parameter',
  'setting.system.param-name': 'Parameter name',
  'setting.system.param-name-description':
    'Converted to camelCase after saving; call it by this name',
  'setting.system.param-value': 'Parameter value',
  'setting.system.remark': 'Remarks',
  'setting.system.confirm-delete-param':
    'Are you sure you want to delete this parameter?',
  'setting.system.confirm-delete': 'Are you sure you want to delete?',
  'setting.content.confirm-convert-webp':
    'Are you sure you want to convert all non-WebP images in the media library to WebP?',
  'setting.content.confirm-convert-webp.content':
    'The replacement may be incomplete, leaving some pages referencing old image URLs that display incorrectly. You will need to find and fix them manually.',
  'setting.content.confirm-thumbnal':
    'Are you sure you want to regenerate thumbnails?',
  'setting.content.confirm-thumbnal.content':
    'If you just changed the thumbnail size but have not saved, cancel this dialog, save first, then click regenerate.',
  'setting.content.editor': 'Default editor',
  'setting.content.editor.fulltext': 'Rich text editor',
  'setting.content.editor.markdown': 'Markdown editor',
  'setting.content.editor.simple': 'Simple editor',
  'setting.content.editor.description':
    'The rich text editor is recommended for general use; Markdown has a steeper learning curve. Choose the simple editor if you need full control over the HTML',
  'setting.content.remote-download': 'Download remote images',
  'setting.content.outlink-filter': 'External link handling',
  'setting.content.outlink-filter.allow': 'Keep links',
  'setting.content.outlink-filter.remove': 'Remove links',
  'setting.content.outlink-filter.nofollow': 'Add Nofollow',
  'setting.content.urltoken': 'Custom URL format',
  'setting.content.urltoken.long': 'Full pinyin',
  'setting.content.urltoken.short': 'Initial letters',
  'setting.content.urltoken.description':
    'Defaults to the full pinyin of the title. If you choose initial letters, only the first letter of each Chinese character is used (for English, the first letter of each word)',
  'setting.content.multi-category': 'Multi-category support for posts',
  'setting.content.notenable': 'Disabled',
  'setting.content.enable': 'Enabled',
  'setting.content.multi-category.description':
    'Multi-category support is disabled by default; enabling it may slow down site loading',
  'setting.content.archive-sort': 'Enable post sorting',
  'setting.content.archive-sort.description':
    'Post sorting is disabled by default; enabling it may slow down site loading',
  'setting.content.auto-match-tag': 'Auto-add post tags',
  'setting.content.auto-match-tag.description':
    'When a post is created, tags are automatically matched from the tag library',
  'setting.content.img-alt-auto': 'Image ALT optimization',
  'setting.content.img-alt-auto.description': 'When enabled, images without an alt attribute in the content are automatically filled with the document title on save (numbered for multiple images). Existing alt values are never overwritten.',
  'setting.content.geo-lint-open': 'Enable GEO publishing check',
  'setting.content.geo-lint-open.description': 'When enabled, saving an article shows GEO structure suggestions (answer block, question headings, source links, author, etc.) after a successful save. Suggestions never block publishing. Off by default.',
  'setting.content.use-webp': 'Enable WebP image format',
  'setting.content.use-webp.description':
    'If you want all uploaded jpg, png and other images to be converted to WebP (to reduce file size), enable this. It only applies to images uploaded after the change.',
  'setting.content.use-webp.description.tips':
    'To convert already uploaded images to WebP, click ',
  'setting.content.use-webp.description.convert':
    'Use the WebP conversion tool',
  'setting.content.convert-gif': 'Convert GIF images to WebP',
  'setting.content.convert-gif.description':
    'If enabled, GIF images are automatically converted to WebP, which removes the animation and turns them into static images.',
  'setting.content.max-page': 'Maximum page number shown in lists',
  'setting.content.max-page.placeholder': 'Defaults to a maximum of 1000 pages',
  'setting.content.max-page.suffix': 'pages',
  'setting.content.max-page.description':
    'To avoid performance issues from loading too much content on one page, do not set this too high',
  'setting.content.max-limit': 'Maximum items per list page',
  'setting.content.max-limit.placeholder': 'Defaults to a maximum of 100 items',
  'setting.content.max-limit.suffix': 'items',
  'setting.content.max-limit.description':
    'To avoid performance issues from loading too much content on one page, do not set this too high',
  'setting.content.quality': 'Image quality',
  'setting.content.quality.placeholder': 'Default: 90',
  'setting.content.quality.description':
    'Image quality only applies to jpg and webp formats. The default quality is 90%',
  'setting.content.quality.plugin':
    'Compressing GIF/PNG/WEBP/AVIF images requires ImageMagick/pngquant. For better compression quality, it is recommended to install ImageMagick/pngquant on your server.',
  'setting.content.resize-image': 'Auto-compress large images',
  'setting.content.resize-width': 'Compress to specified width',
  'setting.content.resize-width.placeholder': 'Default: 800',
  'setting.content.resize-width.suffix': 'pixels',
  'setting.content.thumb-crop': 'Thumbnail mode',
  'setting.content.thumb-crop.bylong': 'Scale proportionally by longest side',
  'setting.content.thumb-crop.byshort': 'Pad by longest side',
  'setting.content.thumb-crop.short-crop': 'Crop by shortest side',
  'setting.content.thumb-size': 'Thumbnail size',
  'setting.content.thumb-size.width': 'Width (px)',
  'setting.content.thumb-size.height': 'Height (px)',
  'setting.content.default-thumb': 'Default thumbnail',
  'setting.content.default-thumb.description':
    'When a post has no thumbnail, the default thumbnail is used instead. It supports a single image, selected random images, or random images from a specified image category',
  'setting.content.default-thumb.thumbs': 'Random images',
  'setting.content.default-thumb.category': 'Image category',
  'setting.content.make-thumb': 'Batch generate thumbnails',
  'setting.system.thumb-size.tips':
    'If you changed the thumbnail size, save first, then click regenerate',
  'setting.safe.admin-captcha': 'Admin panel CAPTCHA',
  'setting.safe.admin-captcha.description':
    'For better site security, it is recommended to enable the admin panel CAPTCHA',
  'setting.safe.captcha': 'CAPTCHA for login, guestbook and comments',
  'setting.safe.captcha.description':
    'To enable the CAPTCHA, use the CAPTCHA tag with JS to refresh the CAPTCHA and submit verification data. Once enabled, frontend users must pass the CAPTCHA to log in, leave messages, or comment',
  'setting.safe.subscriber-captcha': 'Subscription Captcha',
  'setting.safe.subscriber-captcha.description': 'When enabled, the subscription endpoint (/api/subscription) requires a graphic captcha. Disabled by default for legacy themes.',
  'setting.safe.daily-limit': 'Daily submission limit per IP',
  'setting.safe.daily-limit.suffix': 'times',
  'setting.safe.daily-limit.description': '0 means no limit',
  'setting.safe.content-limit': 'Minimum message length',
  'setting.safe.content-limit.suffix': 'characters',
  'setting.safe.interval-limit': 'Message submission interval',
  'setting.safe.interval-limit.suffix': 'seconds',
  'setting.safe.content-forbidden': 'Sensitive word filter for messages',
  'setting.safe.content-forbidden.description':
    'One word per line. Messages or comments containing these words will be rejected.',
  'setting.safe.ua-forbidden': 'Blocked User-Agent',
  'setting.safe.ua-forbidden.description':
    'One per line. Requests using these User-Agents will be rejected.',
  'setting.safe.ip-forbidden': 'Blocked IP addresses',
  'setting.safe.ip-forbidden.description':
    'One per line. Requests from these IPs will be rejected. Supported formats: single IP: 192.168.0.1, IP range: 192.168.0.0/16',
  'setting.safe.trusted_proxies': 'Trusted Proxy Ranges',
  'setting.safe.trusted_proxies.placeholder':
    'Type an IP or CIDR and press Enter; multi-line paste works',
  'setting.safe.trusted_proxies.hint':
    'When the site sits behind a CDN or reverse proxy, enter the CDN origin ranges (IP or CIDR, e.g. 203.0.113.0/24, 2408:4001::/32). Shared by traffic statistics, IP bans and SMS IP limits. Leave empty (default) to keep the original behavior: forwarded headers are used to obtain the real client IP so bans never hit the CDN node, and the server logs a rate-limited warning to prompt configuration. Once set, headers are only trusted from these ranges — forged headers on direct public connections are ignored. Also restrict origin access to CDN ranges via firewall/security group.',
  'setting.safe.trusted_proxies.invalid':
    'Invalid format: must be an IP (e.g. 203.0.113.9) or a CIDR (e.g. 203.0.113.0/24)',
  'setting.safe.trusted_proxies.too_broad':
    '/0 trusts every source and makes client IPs spoofable — enter the actual origin ranges',
  'setting.safe.api-open': 'Enable API',
  'setting.safe.api-open.description':
    'Once enabled, API endpoints can be requested. The content import API is not restricted',
  'setting.safe.api-publish': 'API publish result',
  'setting.safe.api-publish.draft': 'Save as draft',
  'setting.safe.api-publish.normal': 'Publish normally',
  'setting.sensitive.confirm-sync':
    'Are you sure you want to sync the sensitive word list? This will sync the latest sensitive words from the AnQiCMS official website and replace the local list',
  'setting.sensitive.sync-failure': 'Sync failed',
  'setting.sensitive.sync': 'Sync sensitive words',
  'setting.sensitive.sync.list': 'Sensitive word list',
  'setting.sensitive.sync.placeholder': 'Note: one word per line.',
  'setting.sensitive.sync.description':
    'Please enter one sensitive word per line.',
  'setting.contact.username': 'Contact person',
  'setting.contact.cellphone': 'Phone number',
  'setting.contact.address': 'Address',
  'setting.contact.email': 'Email',
  'setting.contact.wechat': 'WeChat ID',
  'setting.contact.qrcode': 'WeChat QR code',
  'setting.contact.more': 'More settings',
  'setting.index.title': 'Homepage title',
  'setting.index.keywords': 'Homepage keywords',
  'setting.index.keywords.tips': 'Separate multiple keywords with a comma',
  'setting.index.description': 'Homepage description',
  'setting.index.sep': 'SEO separator',
  'setting.index.sep.tips': 'Default: - ',
  'setting.index.title.tips': 'Variables are supported',
  'setting.index.params.tips':
    '{sep} SEO separator, default " - "\n(Page {page}) pagination page number\n{siteName} current site name\n{catname} current category name\n{multicatname} current category name including hierarchy\nBuilt-in fields of the "current content" are supported; custom fields are not. Format: {field}\nE.g.: {title} post title\t{keywords} content keywords\t{description} content description',
  'setting.banner.name.require': 'Please enter the group name',
  'setting.banner.confirm-delete':
    'Are you sure you want to delete this Banner?',
  'setting.banner.logo': 'Image',
  'setting.banner.name-link': 'Name / Link',
  'setting.banner.link': 'Link: ',
  'setting.banner.alt': 'ALT: ',
  'setting.banner.description': 'Intro: ',
  'setting.banner.group-list': 'Group Banner list',
  'setting.banner.banner': 'Slideshow',
  'setting.banner.group': 'Slideshow group',
  'setting.banner.group.placeholder': 'Please enter the group name',
  'setting.banner.group.add': 'Add group',
  'setting.banner.logo-name': 'Slideshow image',
  'setting.banner.link-name': 'Link URL',
  'setting.banner.alt-name': 'ALT',
  'setting.banner.description-name': 'Description',
  'setting.banner.move-up': 'Move up',
  'setting.banner.move-down': 'Move down',
  'setting.nav.home': 'Home',
  'setting.nav.confirm-delete':
    'Are you sure you want to delete this navigation item?',
  'setting.nav.types': 'Navigation category management',
  'setting.nav.types.title': 'Navigation category',
  'setting.nav.types.add': 'Add navigation category',
  'setting.nav.types.edit': 'Edit: ',
  'setting.nav.types.name.require': 'Please enter a name',
  'setting.nav.add': 'Add navigation',
  'setting.nav.list': 'Navigation list',
  'setting.nav.outlink': 'External link',
  'setting.nav.archive': 'Post',
  'setting.nav.category': 'Category / Page',
  'setting.nav.internal': 'Built-in',
  'setting.nav.children.add': 'Add sub-item',
  'setting.nav.parent': 'Parent navigation',
  'setting.nav.top': 'Top-level navigation',
  'setting.nav.title': 'Display name',
  'setting.nav.title.description': 'The name shown in the navigation',
  'setting.nav.subtitle': 'Subtitle',
  'setting.nav.subtitle.description':
    'The small text below the navigation name',
  'setting.nav.description': 'Navigation description',
  'setting.nav.type': 'Link type',
  'setting.nav.internal.name': 'Built-in navigation',
  'setting.nav.select-page': 'Select category / page',
  'setting.nav.hide': '(Hidden)',
  'setting.nav.select-archive': 'Select post',
  'setting.nav.link': 'Enter link',
  'setting.nav.link.description':
    'The link must start with http or https, e.g. https://www.anqicms.com/',
  'setting.nav.style': 'Display style',
  'setting.nav.style.description':
    'The navigation style defaults to the default style; you need to control it with custom CSS',
  'setting.nav.sort': 'Display order',
  'setting.nav.sort.description': 'Smaller values appear first; default 99',
  'setting.nav.move-up': 'Move up',
  'setting.nav.move-down': 'Move down',
  'plugin.diyfield.setting': 'Field settings',
  'setting.diyfield.name-duplicate': 'Parameter names must be unique',
  'setting.tab.base': 'Basic info',
  'setting.tab.return': 'Return address',
  'setting.contact.return-address': 'Return shipping address',
  'setting.contact.return-address.description':
    'Shown to the buyer after approval, together with the return shipping form',
  'setting.tab.address': 'Access URLs',
  'setting.tab.runtime': 'Runtime & SEO status',
  'setting.tab.content-base': 'Basic settings',
  'setting.tab.list-rules': 'Listing & rules',
  'setting.tab.image': 'Image thumbnail processing',
  'setting.tab.security-base': 'Basic security',
  'setting.tab.security-comment': 'Guestbook & comment security',
  'setting.tab.social': 'Social media',
  'setting.tab.ai-writing': 'AI API config (Writing/Translation)',
  'setting.tab.ai-assistant': 'AI API config (AI Assistant)',
  'setting.tab.mcp': 'MCP public endpoint',
  'setting.ai.delete-success': 'Deleted successfully',
  'setting.ai.delete-failed': 'Delete failed',
  'setting.ai.save-success': 'Saved successfully',
  'setting.ai.save-failed': 'Save failed',
  'setting.ai.fill-endpoint-info': 'Please complete all endpoint fields',
  'setting.ai.token-generate-first': 'Generate an authentication token first',
  'setting.ai.copied-to-clipboard': 'Config copied to clipboard',
  'setting.ai.copy-failed-manual': 'Copy failed, please copy manually',
  'setting.ai.vip-more-ai':
    'More AI endpoints are VIP features. Click to view VIP plans.',
  'setting.ai.add-custom-endpoint': 'Add custom endpoint',
  'setting.ai.no-custom-endpoint': 'No custom endpoints yet',
  'setting.ai.edit-custom-endpoint': 'Edit custom endpoint',
  'setting.ai.mcp-intro':
    'When enabled, third-party AI clients (Claude Desktop, Cursor, Cherry Studio, etc.) can call {tools} intent tools on this site through the MCP protocol for content management, SEO optimization, and more. Endpoint: ',
  'setting.ai.mcp-tools-count': '{count}',
  'setting.ai.mcp-tools-all': 'all',
  'setting.ai.copy-mcp-config': 'Copy config',
  'setting.ai.mcp-server-name': 'Config name (from site name): ',
  'setting.ai.mcp-enable': 'Enable MCP public endpoint',
  'setting.ai.mcp-enable-description':
    'When enabled, third-party AI clients can access this site via the MCP protocol',
  'setting.ai.mcp-token-label': 'Authentication token',
  'setting.ai.mcp-token-placeholder':
    'Click the button on the right to generate a random token',
  'setting.ai.mcp-token-extra':
    "Third-party AI clients must send Authorization: Bearer '{token}' in the request header",
  'setting.ai.mcp-generate-token': 'Generate token',
  'setting.ai.mcp-rate-limit': 'Rate limit (requests/min)',
  'setting.ai.mcp-rate-limit-placeholder': '0 means unlimited',
  'setting.ai.mcp-rate-limit-extra':
    'Prevents excessive calls from third-party AI from overloading the service. 0 means unlimited',
  'setting.ai.mcp-exposed-tools': 'Allowed tools',
  'setting.ai.mcp-exposed-tools-placeholder':
    'Leave empty to allow every default-visible tool (including host-level ones such as shell_exec, fs_* and web); channel chats inherit this list. Enter * to also open gated tools (including risky ones), or list only the intents you need, separated by commas',
  'setting.ai.mcp-exposed-tools-extra':
    'Risky tools such as backup, upgrade, and delete are not enabled by default — add them here to allow. You can also enter a category name (e.g. content, seo) to allow a whole group',
  'setting.ai.mcp-available-tools':
    'Available tools on this site ({count}): click a tool below to add it to the list above; hover to view its description',
  'setting.ai.mcp-risk-level': 'Risk level: ',
  'setting.ai.mcp-default-off': ' (not allowed by default, add it manually)',
  'setting.ai.mcp-invoke-admin': 'API call identity',
  'setting.ai.mcp-invoke-admin-none': 'Not allowed',
  'setting.ai.mcp-invoke-admin-required': 'Please choose an API call identity',
  'setting.ai.mcp-invoke-admin-extra':
    'Choose which admin account the AI uses when calling site APIs. The first admin is pre-selected on first visit. If not allowed, the AI cannot call any backend API',
  'setting.ai.mcp-exposure-mode': 'Access level',
  'setting.ai.mcp-exposure-mode-attention':
    'Choose an access level first, otherwise the AI cannot access your site data',
  'setting.ai.mcp-exposure-mode-required': 'Please choose an access level',
  'setting.ai.mcp-exposure-mode-off': 'Off (AI cannot access data)',
  'setting.ai.mcp-exposure-mode-read': 'Read only',
  'setting.ai.mcp-exposure-mode-read-write':
    'Read + write (default, recommended)',
  'setting.ai.mcp-exposure-mode-all':
    'Full (including delete, use with caution)',
  'setting.ai.mcp-exposure-mode-extra':
    'Controls what the AI can do on your site: read only views, read + write can add and edit, full also allows delete. Pick the call identity first',
  'setting.ai.mcp-exposure-allow-ns': 'Allowed modules',
  'setting.ai.mcp-exposure-allow-ns-placeholder':
    'Optional, separate with commas, e.g. archive, category',
  'setting.ai.mcp-exposure-allow-ns-extra':
    'Let the AI access only these modules; leave empty to allow all',
  'setting.ai.mcp-exposure-deny-ns': 'Blocked modules',
  'setting.ai.mcp-exposure-deny-ns-extra':
    'Stop the AI from accessing these modules; takes priority over the allowed list',
  'setting.ai.mcp-exposure-deny-endpoints': 'Blocked APIs',
  'setting.ai.mcp-exposure-deny-endpoints-placeholder':
    'Optional, separate with commas, e.g. POST /archive/detail',
  'setting.ai.mcp-exposure-deny-endpoints-extra':
    'Stop the AI from accessing specific individual APIs',
  'setting.ai.endpoint-name': 'Endpoint name',
  'setting.ai.endpoint-name-example': 'e.g. My DeepSeek',
  'setting.ai.endpoint-name-required': 'Please enter the endpoint name',
  'setting.ai.api-url': 'API URL',
  'setting.ai.api-url-required': 'Please enter the API URL',
  'setting.ai.api-key-required': 'Please enter the API key',
  'setting.ai.model': 'Model',
  'setting.ai.model-required': 'Please enter the model name',
  'setting.ai.thinking-mode': 'Reasoning mode',
  'setting.ai.thinking-on': 'On',
  'setting.ai.thinking-off': 'Off',
  'setting.ai.max-tokens': 'Max response length',
  'setting.ai.timeout-seconds': 'Request timeout',
  'setting.currency.currency-name': 'Currency name',
  'setting.currency.currency-code': 'International currency code',
  'setting.currency.currency-code.description':
    'For example: CNY, USD, EUR, etc.',
  'setting.currency.currency-symbol': 'Currency symbol',
  'setting.currency.currency-symbol.description': 'For example: ￥, $, €, etc.',
  'setting.shop.info': 'Shop Information',
  'setting.shop.name': 'Shop Name',
  'setting.shop.name-description':
    'The name of the shop, will be displayed on the shop homepage',
  'setting.shop.logo': 'Shop Logo',
  'setting.shop.logo-description':
    'The shop logo will be displayed on the header and shop homepage',
  'setting.shop.description': 'Shop Introduction',
  'setting.shop.description-placeholder': 'Please enter shop introduction',
  'setting.shop.description-description':
    'A simple introduction of the shop, will be displayed on the shop homepage',
  'setting.shop.business-hours': 'Business Hours',
  'setting.shop.business-hours-placeholder':
    'For example: Monday to Sunday 9:00-18:00',
  'setting.shop.business-hours-description': 'The business hours of the shop',
  'setting.shop.delivery-location': 'Delivery Location',
  'setting.shop.delivery-location-placeholder':
    'Please enter delivery location',
  'setting.shop.shipping-time': 'Estimated Shipping Time',
  'setting.shop.shipping-time.suffix': 'days',
  'setting.shop.shipping-time-placeholder':
    'For example: Ship within 48 hours after order placement',
  'setting.shop.shipping-time-description':
    'The estimated shipping time for orders',
  'setting.shipping.logistics': 'Shipping Settings',
  'setting.shipping.units': 'Length Unit List',
  'setting.shipping.add-unit': 'Add Unit',
  'setting.shipping.length-unit-name': 'Length Unit Name',
  'setting.shipping.volume-unit-name': 'Volume Unit Name',
  'setting.shipping.ratio-to-m': 'Divisor to m',
  'setting.shipping.ratio-to-m.suffix': 'm',
  'setting.shipping.weight-units': 'Weight Unit List',
  'setting.shipping.weight-unit-name': 'Weight Unit Name',
  'setting.shipping.ratio-to-kg': 'Divisor to kg',
  'setting.shipping.ratio-to-kg.suffix': 'kg',
  'setting.shipping.volumetric-divisor': 'Volumetric Weight Divisor',
  'setting.shipping.volumetric-divisor-placeholder': 'Please enter divisor',
  'setting.shipping.volumetric-divisor-description':
    'Volumetric Weight (kg) = Volume (cm³) / Divisor. 0 means disabled. Common values: 6000 for domestic express, 5000 for international logistics.',
  'setting.shipping.sale-countries':
    'Sellable Countries/Regions',
  'setting.shipping.sale-countries-placeholder':
    'Select sellable countries/regions',
  'setting.shipping.sale-countries-description':
    'Leave empty for no restriction (all countries/regions can save addresses and place orders). Once selected, only listed countries/regions are allowed.',
  'setting.system.shop-mode': 'Site Mode',
  'setting.system.shop-mode-description':
    'Content mode keeps only CMS features and disables all mall menus and shop APIs; Shop mode enables all shop features. Switching does not affect existing data.',
  'setting.system.shop-mode.normal': 'Content Mode',
  'setting.system.shop-mode.shop': 'Shop Mode',
  'setting.system.shop-mode.confirm': 'Switch site mode?',
  'setting.system.shop-mode.confirm-content':
    'Mall menus and frontend shop APIs will be enabled or disabled as a whole. Existing data is not affected. Continue?',
  'setting.system.shop-mode.confirm-ok': 'Switch',
  'setting.system.shop-mode.confirm-cancel': 'Cancel',
  'setting.shop.delivery-latitude': 'Shipping address latitude',
  'setting.shop.delivery-longitude': 'Shipping address longitude',
  'setting.shop.delivery-longitude-description': 'Longitude and latitude can be obtained from Google Maps or https://lbs.qq.com/getPoint/',
  'setting.help.system.title': 'Site settings',
  'setting.help.system.description':
    'Configure basic site information such as site name, logo, site address, timezone, language and operating mode.',
  'setting.help.tdk.title': 'Homepage TDK',
  'setting.help.tdk.description':
    'Set the homepage title, keywords and description to improve search engine and AI indexing.',
  'setting.help.content.title': 'Content settings',
  'setting.help.content.description':
    'Configure default rules for publishing, image processing, comments and content display.',
  'setting.help.safe.title': 'Security settings',
  'setting.help.safe.description':
    'Configure captcha, login protection, API rate limits and other security policies.',
  'setting.help.nav.title': 'Navigation',
  'setting.help.nav.description':
    'Configure navigation links for the header, footer and other positions.',
  'setting.help.banner.title': 'Banners',
  'setting.help.banner.description':
    'Manage banners and slideshows on the homepage or specified positions.',
  'setting.system.tab.base.help':
    'Basic information: the site name, logo and other details shown on the frontend and generated pages.',
  'setting.system.tab.address.help':
    'Site address: the public URL of the site. Make sure it matches your production domain.',
  'setting.system.tab.runtime.help':
    'Runtime and SEO status: site switch, spider access control and site mode.',
  'setting.system.tab.diy.help':
    'Custom parameters: key-value pairs callable from templates.',
};
