<div align="center"><a name="readme-top"></a>

<img height="180" src="docs/anqicms.svg" />

# AnQiCMS: An Enterprise Content Management System Based on Go

<div align="center">
<a href="https://github.com/fesiong/anqicms/releases"><img alt="GitHub release" src="https://img.shields.io/github/release/fesiong/anqicms.svg?style=flat-square&include_prereleases" /></a>
<a href="https://hub.docker.com/r/anqicms/anqicms"><img alt="Docker pulls" src="https://img.shields.io/docker/pulls/anqicms/anqicms?style=flat-square" /></a>
<a href="https://github.com/fesiong/anqicms/commits"><img alt="GitHub last commit" src="https://img.shields.io/github/last-commit/fesiong/anqicms.svg?style=flat-square" /></a>
</div>

[Official](https://www.anqicms.com) · [Docs](https://www.anqicms.com/help) · [Demo](https://demo.anqicms.com) · [GitCode](https://gitcode.com/anqicms/anqicms) · [Changelog](./CHANGELOG.md) · English · [中文](./README.md)

</div>

## About AnQiCMS

AnQiCMS is an enterprise-grade content management system developed in GoLang, evolved from the GoBlog project. It focuses on "security" and "enterprise applications" as its core advantages. Built with Go's high-performance architecture, it reduces memory usage by approximately 80% compared to PHP-based CMS solutions. It supports multi-site, multilingual management, and AI content creation, making it suitable for scenarios such as small and medium enterprise websites, marketing sites, government portals, and cross-border e-commerce platforms.

**Core Technical Features:**
- **Tech Stack**: GoLang + Iris Framework + GORM
- **Performance**: Significantly faster page loading compared to traditional PHP CMS, capable of handling approximately 5 million PV on a single server
- **Security**: Built-in JWT authentication, sensitive word filtering, and anti-crawling disruption codes to defend against SQL injection and XSS attacks
- **SEO Support**: Pseudo-static URLs, 301 redirects, automatic sitemap generation, Baidu/Bing active push, and anchor text management

## Why Choose a Go-Based CMS

Traditional CMS systems face challenges with high server resource consumption and slow page loading in large-scale content management scenarios. PHP-based CMS solutions are prone to security vulnerabilities, with frequent incidents of website defacement and unauthorized access. AnQiCMS leverages Go's concurrency advantages and compiled nature to provide a more stable runtime environment with lower resource consumption, while reducing website attack risks through built-in security mechanisms.

**Vision: To make every website secure.**

## Quick Start

### Quick Deployment

- [One-Click Deployment with aaPanel](https://www.anqicms.com/help/3633.html)
- [LNMP Command Deployment](https://www.anqicms.com/courses/3486.html)

Quick Start with Docker

```bash
docker pull anqicms/anqicms:latest
docker run -d --name anqicms -p 8001:8001 anqicms/anqicms:latest
```

### Database Engines (MySQL / PostgreSQL)

The same binary supports both MySQL (default) and PostgreSQL (version 12+, 14+ recommended, no extensions required).

- **At install time**: both the installation page and the admin site form let you choose the database type. PostgreSQL defaults to port 5432 and `ssl_mode=prefer` (use `disable` on a local/private network). A missing database is created automatically when the role has `CREATEDB`; otherwise create an empty database first.
- **Config file**: the `mysql` section of `config.json` is the default connection config (legacy configs without `driver` are treated as MySQL):

  ```json
  {
    "mysql": {
      "driver": "postgres",
      "host": "127.0.0.1",
      "port": 5432,
      "database": "anqicms",
      "user": "anqicms",
      "password": "***",
      "sslmode": "disable"
    },
    "server": { "pg_max_open_conns": 0 }
  }
  ```

- **Environment variables**: `DATABASE_DRIVER=postgres`, with `DATABASE_URL=postgres://...` (takes precedence) or `PG_HOST/PG_PORT/PG_DATABASE/PG_USER/PG_PASSWORD`. Existing `MYSQL_*` variables remain supported.
- **Connection pool**: PostgreSQL `max_connections` is instance-wide (default 100) and shared by all sites. Each site gets `floor((max_connections - superuser_reserved_connections) * 0.8 / expected sites)`, clamped to 4–50 (`maxIdle = maxOpen / 2`); set `server.pg_max_open_conns` to override the per-site limit. With more than ~30 sites put PgBouncer in front (transaction pooling; avoid session-level `SET` and cross-transaction temp tables).
- **Docker**: set your own `PG_PASSWORD` in `.env` (`docker-compose.yml` no longer ships a default password), then run `docker compose --profile postgres up -d postgres`, configure `DATABASE_DRIVER=postgres` and `PG_*` as in `.env.example`, then start `anqicms`.
- **Backup & restore**: each engine uses its own SQL format inside the same `.zip` container (`database.sql` + template files). A MySQL backup cannot be restored on PostgreSQL and vice versa; there is no cross-engine data migration tool. PostgreSQL restores finish with `ANALYZE` so bulk-imported tables get fresh planner statistics.
- **Dual-engine verification**: `scripts/ci_dual_engine_smoke.sh` runs install + full endpoint smoke, `scripts/verify_mysql_schema_diff.sh` checks MySQL schema zero drift, and `scripts/verify_perf_baseline.sh` produces the performance baseline (identical seed, 6 key queries, 1.20x threshold on round-trip-adjusted p50, JSON report with `EXPLAIN` plans). The 30-site pool stress test is `go test ./provider/ -run TestPGPoolBudget30SitesStress` (needs `ANQICMS_PG_TEST_*`); CI lives in `.github/workflows/dual-engine.yml`.

### Demo Site

Frontend: [https://demo.anqicms.com](https://demo.anqicms.com)  
Backend: [https://demo.anqicms.com/system](https://demo.anqicms.com/system)  
User: `admin`  
Password: `123456`  

### Help

[Template Documentation](https://www.anqicms.com/manual)  
[Usage Guide](https://www.anqicms.com/help)  
[API Documentation](https://www.anqicms.com/anqiapi)

> Warm reminder: Most documents are written in Chinese. If you are an English user, please use the browser's built-in translation function to translate them yourself.

## Core Features

### Multi-Site & Multilingual
- **Multi-Site Management**: Supports managing multiple independent sites, ideal for multi-brand or multi-theme websites
- **Multilingual Site Support**: Enables configuration and switching of multilingual sites with full-page HTML translation, suitable for internationalization

### SEO Optimization Tools
- **Pseudo-Static Rule Management**: Supports custom pseudo-static URLs to optimize search engine indexing
- **Automatic Sitemap Generation**: Automatically generates a site sitemap to facilitate search engine crawling
- **Link Push Management**: Pushes new content to search engines to speed up indexing (supports Baidu/Bing active push)
- **301 Redirect Management**: Set up URL redirects to improve SEO and user experience
- **Robots.txt Configuration**: Customize the Robots.txt file to control search engine crawling
- **Anchor Text Management**: Configure automatic internal keyword linking for SEO
- **Keyword Library Management**: Centralized management of SEO keywords

### Content Management & Security
- **Custom Content Models**: Define specific content models for flexible content structures
- **Content Security Settings**: Sensitive word filtering and keyword replacement, plus content review to ensure compliance
- **Anti-Crawling Disruption Code**: Generates disruption codes to protect content from bulk scraping
- **Document Recycle Bin**: Recover deleted documents to prevent accidental data loss
- **Backup and Recovery**: Supports data (including static files) backup and recovery to ensure data security
- **reCAPTCHA**: Integrates reCAPTCHA into forms to strengthen bot protection

### AI & Automation
- **AI Chat & Agent**: Built-in AI Chat assistant with a set of AI tools spanning content, SEO, operations, and commerce domains, orchestratable by an AI Agent
- **MCP Server**: Built-in MCP (Model Context Protocol) server; the tool surface is unified and consolidated on an "intent catalog", with Bearer Token authentication and round-level operation approval (write operations confirmed in a batch), ready to be consumed by external AI clients such as Claude and Cursor
- **AI Skill System (Skills)**: Built-in, extensible AI skills covering content planning, SEO analysis, batch operations, site health checks, troubleshooting, template development, and API development
- **AI Visual Template Editing**: Modify template code directly with AI assistance
- **AI Writing**: AI-powered content creation assistance (since April 2023)
- **AI Auto-Tagging / AI Drawing / AI TDK**: Automatically generate tags, images, and title/keywords/description when creating articles
- **LLMs.txt Support**: Automatically generates site LLMs.txt file for large language models to understand and index website content
- **Structured Data**: Supports JSON-LD and other structured data output to enhance search engine understanding of page content
- **Batch Document Import**: Supports batch importing documents via ZIP archives and Excel spreadsheets, suitable for large-scale content migration
- **Scheduled Publishing**: Set up timed content publishing for automated operations
- **Content Collection**: Automatic content collection from other websites
- **Automatic Title Images**: Automatically assigns images based on title content

### User & Business Features
- **User Management and VIP Grouping**: Set access permissions for different user groups
- **WeChat Official Account Integration**: Integrates with WeChat official accounts for content distribution
- **Order Management**: Built-in order management for e-commerce and service payment sites
- **Finance Management Module**: Records financial data and manages transaction details
- **Distribution Management**: Configure distribution channels for referral-based growth

### Other Tools
- **Global Settings**: Centralized management of all system configurations
- **Navigation Settings**: Manage navigation bars
- **Single Page Management**: Tools for privacy policies, "About Us" pages, etc.
- **Site-Wide Replacement Tool**: Batch replace keywords or links
- **Email Notifications**: Send email alerts triggered by events such as registration or comments
- **Email Subscription & Campaigns**: Supports site email subscription, subscriber management, and bulk campaigns with progress reporting
- **Watermark Management**: Add watermarks to images to protect copyrights
- **Static Page Caching**: Improve page load speed and reduce server load
- **Traffic and Spider Statistics**: Track website visits and search engine crawler activities

## AnQiCMS Development History

AnQiCMS originated from the GoBlog project in 2019. After multiple refactoring and feature expansions, it was officially renamed AnQiCMS in May 2022, gradually evolving into an enterprise-grade content management system.

- **Latest**
  > Continuous iteration and optimization, with AI deeply integrated into content creation and site management, supporting AI Agent, MCP protocol, and multilingual global operations
- **December 31, 2026, v3.9.2 Released**
  > Security hardening: fixed inverted draft-preview UA gate now backed by signed tokens, member post ownership bypass via id, SVG/MathML rawtext XSS in member HTML sanitizing, empty email verification code bypass, retailer info and sub-site login privilege escalation, and template package name path traversal; mapped remaining admin APIs to menu permissions with a minimal login-only whitelist; added GEO per-field seed source records, user email search, and current-time default for draft publishing; fixed recycle bin for product models and draft deletion, shared cache mutation in tag rendering, and user group filter bound to userId
- **December 28, 2026, v3.9.1 Released**
  > Security hardening: fixed unauthorized PII leakage, API-switch bypass, unauthenticated DoS and silently ignored arguments on the public GraphQL endpoint, fixed Zip Slip in site migration static import, and cleared all frontend dependency audit findings; added self-hosted statistics P1–P3, conversion attribution, scheduled backups with private OSS storage, and incremental/delayed/scheduled sitemap rebuilds; moved trusted proxy CIDRs to Content Security Settings
- **December 22, 2026, v3.9.0 Released**
  > Added GEO Visibility Monitoring (P0+P1): monitor settings, question bank, AI answer samples (with citations and screenshots), source ledger, visibility dashboard, remediation actions, and content brief generation, with CSV import/export, batch operations, and own-citation recomputation; six new tables are created automatically during the version upgrade; new default-open `seo_geo` MCP tool
- **October 20, 2026, v3.6.7 Released**
  > Settings save endpoints now support partial updates, so changing one field no longer wipes sibling config; added automatic image alt text with a site-wide backfill endpoint (GEO retrievability); fixed sitemap wiping real config on a single "generate" click, object storage uploads failing for filenames with parentheses or spaces, captcha responses being replayed from cache, template switches still rendering the old template, and meaningless UUIDs in editor HTML
- **October 8, 2026, v3.6.6 Released**
  > Security fixes: SQL injection through the list ordering parameter, and sub-site jump login that treated the stored password hash as the shared secret (now a server-issued, short-lived single-use ticket); when a security gate blocks a call, the caller now gets the reason and what to do next
- **October 7, 2026, v3.6.5 Released**
  > MCP tool layer rebuilt on an "intent catalog" with a consolidated tool surface and round-level operation approval; added email subscription & campaigns and an enriched AI skill system; fixed several security issues including database password / SMTP authorization code leakage
- **June 16, 2026, v3.6.0 Released**
  > Major AI leap: AI Chat with 80+ built-in AI tools, MCP protocol support, AI Skill system, and city sub-site features
- **January 5, 2026, v3.5.5 Released**
  > Comprehensive AI upgrade: AI editor and AI image generation launched, enhanced writing and translation experience
- **July 6, 2025, v3.5.0 Released**
  > Introduced system Hook extension mechanism, Akismet anti-spam integration, and enhanced template tag capabilities
- **March 17, 2025, v3.4.7 Released**
  > Multilingual enhancement, supporting full-page HTML translation
- **November 11, 2024, v3.4.1 Released**
  > Introduced multi-language site support, enhancing global service capabilities
- **September 5, 2024, v3.3.12 Released**
  > Optimized document query efficiency, reduced resource consumption, improved performance for large-scale article scenarios
- **May 1, 2024, v3.3.5 Released**
  > Added image watermark support
- **October 24, 2023, v3.2.5 Released**
  > Added multilingual translation and Markdown editor support
- **April 15, 2023, v3.1.1 Released**
  > Integrated AI automatic writing functionality
- **December 5, 2022, v3.0.0 Released**
  > Multi-site mode support, simplified deployment, added enterprise site features
- **May 30, 2022, v2.1.0 Released**
  > Officially renamed AnQiCMS, with standard CMS functionality
- **February 16, 2021, v2.0.0-alpha Released**
  > Transitioning from a blog system to a content management system
- **January 21, 2021, GoBlog v1.0.0 Released**
  > Enhanced blog version with admin panel and SEO features
- **December 1, 2020, GoBlog v0.5 Released**
  > Rewritten with Iris framework, basic blog functionality
- **November 19, 2019, GoBlog v0.1 Released**
  > Gin-based version with front-end and back-end separation

## Technical Dependencies

- [gorm](https://github.com/go-gorm/gorm) - ORM Framework
- [iris](https://github.com/kataras/iris) - Web Framework
- [jwt](https://github.com/golang-jwt/jwt) - JWT Authentication
- [sego](https://github.com/huichen/sego) - Chinese Word Segmentation
- [gorequest](https://github.com/parnurzeal/gorequest) - HTTP Request Library
- [goquery](https://github.com/PuerkitoBio/goquery) - HTML Parsing
- [chromedp](https://github.com/chromedp/chromedp) - Browser Automation
- [markdown](https://github.com/gomarkdown/markdown) - Markdown Parsing
- [webp](https://github.com/chai2010/webp) - WebP Image Processing
- [cron](https://github.com/robfig/cron) - Task Scheduling
- [open-golang](https://github.com/skratchdot/open-golang) - File Opening Utility
- [go-qrcode](https://github.com/skip2/go-qrcode) - QR Code Generation

## Access The Admin Backend

If you clone the code from GitHub and compile it yourself, you need to compile the admin backend code first. The admin code is at https://github.com/fesiong/anqicms-admin.

You can also download the latest release from the admin backend releases and unzip `system.zip` into the `system` folder in the project root directory.

The default backend URL is `http://127.0.0.1:8001/system`

Default admin credentials (for non-initialized installations):

Account: `admin`

Password: `123456`

## Documentation & Examples

[Demo Website](https://www.anqicms.com/manual) · [Development Docs](https://www.anqicms.com/help)

## Issue Feedback

If you encounter any problems, please open an issue on GitHub.

You can also add WeChat: `websafety` to join the Golang development learning group.

![Scan the QR Code](https://www.anqicms.com/uploads/202211/09/1a55bfcde55aa2d6.webp)

## License

AGPL-3.0 license

Copyright (c) 2019-NOW  AnQiCMS <tpyzlxy@gmail.com>
