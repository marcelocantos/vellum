// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Identity of one collapsible thing: a contents branch, a disclosure, or
// a source fold. chrome.js and the editor both use this file. The page
// inlines it as a classic script (a leading "export" is removed); the
// editor imports it.
//
// A thing's base is the array 6e2cd15 stored for one that stood alone:
// the heading path, the disclosure's heading path and summary, or a
// fold's heading lines plus its line hash. The base never contains a
// generated id or a disclosure's body.
//
// Things with the same base are identical. Every member of that group,
// including the first, takes a key that records its order in the group.
// A saved key with no order matched the whole group, so it is not applied
// to one of them. A base that occurs once keeps its saved key, so a
// choice from 6e2cd15 still applies.

export function assignSectionKeys(items) {
  const counts = new Map();
  for (let i = 0; i < items.length; i++) {
    const id = JSON.stringify(items[i].base);
    counts.set(id, (counts.get(id) || 0) + 1);
  }
  const seen = new Map();
  const out = new Array(items.length);
  for (let i = 0; i < items.length; i++) {
    const id = JSON.stringify(items[i].base);
    const ordinal = seen.get(id) || 0;
    seen.set(id, ordinal + 1);
    const identical = counts.get(id);
    out[i] = {
      key: identical > 1 ? JSON.stringify([id, ordinal]) : id,
      ordinal: ordinal,
      identical: identical,
    };
  }
  return out;
}

// foldSignature fingerprints a source line the way 6e2cd15 did: FNV-1a
// over UTF-16 code units. A fence's label is its opening line plus its
// first line of code, so two fences with the same opener still differ
// when their first lines differ. The hash is the signed 32-bit value
// Math.imul returns; a zero-fill would change keys already stored.
export function foldSignature(label) {
  let hash = 0x811c9dc5;
  for (let i = 0; i < label.length; i++) hash = Math.imul(hash ^ label.charCodeAt(i), 0x01000193);
  return hash;
}

// Names that are not a section's open or closed choice.
export function reservedSectionNames() {
  return ["sidebar", "drawer", "folds", "_stale", "_staleFolds"];
}

// reconcileSections drops a boolean choice only after a second view in
// which its section is still gone. The first absence lists the key in
// _stale and keeps the choice, so a file rewritten in two steps (gone,
// then back) does not forget it. A key that is here again leaves _stale.
// Returns the object to store, or null when nothing changed.
export function reconcileSections(saved, presentKeys) {
  const present = presentKeys instanceof Set ? presentKeys : new Set(presentKeys);
  const reserved = new Set(reservedSectionNames());
  const stale = new Set(Array.isArray(saved._stale) ? saved._stale : []);
  const next = {};
  for (const key of Object.keys(saved)) next[key] = saved[key];
  const nextStale = [];
  let changed = false;
  for (const key of Object.keys(saved)) {
    if (reserved.has(key)) continue;
    if (typeof saved[key] !== "boolean") continue;
    if (present.has(key)) {
      if (stale.has(key)) changed = true;
      continue;
    }
    if (stale.has(key)) {
      delete next[key];
      changed = true;
    } else {
      nextStale.push(key);
    }
  }
  const prevStale = JSON.stringify(Array.isArray(saved._stale) ? saved._stale : []);
  if (nextStale.length) next._stale = nextStale;
  else delete next._stale;
  if (JSON.stringify(nextStale) !== prevStale) changed = true;
  return changed ? next : null;
}

// reconcileFolds is the same two-view rule for source folds. foldedKeys
// are the lines folded now. presentKeys are every fold anchor in the
// file. A stored fold that is not among them is kept once, then dropped.
// Returns the object to store, or null when nothing changed.
export function reconcileFolds(saved, foldedKeys, presentKeys) {
  const present = presentKeys instanceof Set ? presentKeys : new Set(presentKeys);
  const prev = Array.isArray(saved.folds) ? saved.folds : [];
  const stale = new Set(Array.isArray(saved._staleFolds) ? saved._staleFolds : []);
  const kept = [];
  const nextStale = [];
  for (let i = 0; i < prev.length; i++) {
    const key = prev[i];
    if (present.has(key)) continue;
    if (stale.has(key)) continue;
    nextStale.push(key);
    kept.push(key);
  }
  const folds = foldedKeys.concat(kept);
  const next = {};
  for (const key of Object.keys(saved)) next[key] = saved[key];
  if (folds.length) next.folds = folds;
  else delete next.folds;
  if (nextStale.length) next._staleFolds = nextStale;
  else delete next._staleFolds;
  if (JSON.stringify(next) === JSON.stringify(saved)) return null;
  return next;
}
