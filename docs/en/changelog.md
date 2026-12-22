# Changelog

## 2.13.0 (2026-12-22)

### Features

* Disabled forever shares and near-unlimited downloads with hard 100-download / 30-day caps and legacy-data migration; account and file renewal now require password verification with renewal windows, cooldowns, and absolute caps; cookies and JWTs enforce current session lifetimes.
* Added persistent automatic IP failure blacklisting, admin IP/CIDR blacklist maintenance, and configurable rate limits.
* Added admin-configurable default expiry mode/value, file-renewal days, unfinished upload retention, and rate limits; fixed default user validity consistency and built-in admin personal usage/file ownership.
* Admin file management can search by responsible owner; the console gained a top-left Personal Space / Admin Console workspace switch with route memory and polished personal pages.

### Bug Fixes

* Fixed legacy shares bypassing new caps after upgrade, admin renewals rolling forward from the action time, successful metadata previews escalating to IP blacklisting, presigned uploads ignoring retention settings, and built-in admin lifetime download totals staying zero.
* Fixed shorter session policies leaving older built-in admin tokens valid for their original lifetime and normalized inconsistent default configuration values.

## 2.12.0 (2026-12-22)

### Features

* Added SHA-256 file content deduplication with `ref_cnt` across regular, chunked, presigned proxy, and presigned direct uploads; physical files are removed only after the last reference disappears.
* Added unified username / email + password login on the public theme so regular users can sign in and upload with clear admin boundaries.
* Redesigned the first-run setup page and success page with consistent responsive layouts and the admin account shown after setup.
* Added the Qingyu Share brand icon for docs, console, and themes; rewrote the Chinese and English READMEs.

### Bug Fixes

* Fixed the public login only accepting a password, which prevented regular users from signing in after setup.
* Fixed the narrow admin-account panel and width mismatch on the setup page.
* Hardened atomic email code consumption, guest chunk session isolation, and cross-user / admin authorization regression coverage.

## [Unreleased]

<!-- Current release: 2.13.0 x-release-please-version -->

### Added

- Added a global storage capacity limit with concurrency-safe reservations for regular, chunked, presigned, and admin file uploads.
- Added the storage reservation migration and stale upload cleanup so failed, cancelled, or expired uploads release reserved capacity.
