# Backend Development Guidelines

> Best practices for backend development in this project.

---

## Overview

This directory contains guidelines for backend development. Fill in each file with your project's specific conventions.

---

## Guidelines Index

| Guide | Description | Status |
|-------|-------------|--------|
| [Release Pipeline](./release-pipeline.md) | GoReleaser hybrid pipeline: asset name contract, goreleaser gotchas, snapshot verification protocol | Filled |
| [Version Parsing](./version-parsing.md) | Single source of truth for version-string helpers, the `CompareVersions` comparison contract, Resolve routing rule, real-world form registry | Filled |
| [Query Cache](./query-cache.md) | available-cache.json contract: patchOf as the sole LatestPatch entry, key/entry rules, locking, no-local-state rule | Filled |
| [Bootstrap Guard](./bootstrap-guard.md) | Volatile-location guard: Temp/GOTMPDIR/GOCACHE/go env file roots, ExeInVolatileDir shared by PATH & profile writers, integration ordering constraint | Filled |
| [Directory Structure](./directory-structure.md) | Module organization and file layout | To fill |
| [Database Guidelines](./database-guidelines.md) | ORM patterns, queries, migrations | To fill |
| [Error Handling](./error-handling.md) | Error types, handling strategies | To fill |
| [Quality Guidelines](./quality-guidelines.md) | Code standards, forbidden patterns | To fill |
| [Logging Guidelines](./logging-guidelines.md) | Structured logging, log levels | To fill |

---

## How to Fill These Guidelines

For each guideline file:

1. Document your project's **actual conventions** (not ideals)
2. Include **code examples** from your codebase
3. List **forbidden patterns** and why
4. Add **common mistakes** your team has made

The goal is to help AI assistants and new team members understand how YOUR project works.

---

**Language**: All documentation should be written in **English**.
