---
type: rule
scope: repo
title: todo-due-is-optional
status: accepted
---

Create and update may omit the due date. Omitting it on update leaves the stored date unchanged. JSON `null` clears it.
