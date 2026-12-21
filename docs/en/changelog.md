# Changelog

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

<!-- Current release: 2.12.0 x-release-please-version -->

### Added

- Added a global storage capacity limit with concurrency-safe reservations for regular, chunked, presigned, and admin file uploads.
- Added the storage reservation migration and stale upload cleanup so failed, cancelled, or expired uploads release reserved capacity.
