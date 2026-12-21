<script setup lang="ts">
import type { ObjectRef } from '@v8s/client';

import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';

import ActionBar from '@/components/ActionBar.vue';
import BusySpinner from '@/components/BusySpinner.vue';
import ClusterElevateMenu from '@/components/ClusterElevateMenu.vue';
import NamespaceMenu from '@/components/NamespaceMenu.vue';
import NodeMenu from '@/components/NodeMenu.vue';
import ResourceTable from '@/components/ResourceTable.vue';
import { getPodsAll, kinds } from '@/lib/agent.ts';
import { NODES_GVR } from '@/lib/cluster-overview.ts';
import { phaseColor } from '@/lib/colors.ts';
import { guessCounts, guessUsage, planColumns } from '@/lib/columns.ts';
import { formatCount } from '@/lib/format.ts';
import { kindLabel, labelFromGvr, resolveKind } from '@/lib/kinds.ts';
import { kindLoading } from '@/lib/loading.ts';
import { useResourceView } from '@/lib/resource-view.ts';
import { PODS_GVR } from '@/lib/route.ts';
import { keyAction } from '@/lib/row-keys.ts';
import { decorFor } from '@/lib/table-decor.ts';
import { isPhone, isShort as compact, usePageVisible } from '@/lib/viewport.ts';
import { useVpaIndex, vpaWantKey } from '@/lib/vpa-status.ts';
import { useClustersStore } from '@/stores/clusters.ts';
import { useSettingsStore } from '@/stores/settings.ts';
import { isFiltered, useTableStore } from '@/stores/table.ts';
import { useUiStore } from '@/stores/ui.ts';

const props = defineProps<{ gvr: string }>();

const table = useTableStore();
const clusters = useClustersStore();
const settings = useSettingsStore();
const ui = useUiStore();
const state = table.of(props.gvr);
// Pods and nodes subscribe with a guess of the usage flag (known keys, saved layout, sort), so the first rows already carry usage.
const countsGuess = guessCounts(props.gvr, settings.layout(props.gvr), state.sort);
const { handle, counts, chips, hasTone } = useResourceView(props.gvr, {
    usage:
        !(clusters.states.length > 0 && clusters.states.every(s => s.metrics === 'absent')) &&
        guessUsage(props.gvr, settings.layout(props.gvr), state.sort),
    counts: countsGuess
});
const podsAll = props.gvr === PODS_GVR ? getPodsAll() : null;

onMounted(() => (table.currentGvr = props.gvr));
onBeforeUnmount(() => {
    if (table.currentGvr === props.gvr) table.currentGvr = '';
});

const kind = computed(() => kinds.value.find(k => k.gvr === props.gvr));
const title = computed(() => (kind.value ? kindLabel(kind.value) : labelFromGvr(props.gvr)));
const namespaced = computed(() => kind.value?.namespaced ?? true);
const starred = computed(() => settings.isStarred(props.gvr));

const showCluster = computed(() => clusters.activeIds.length > 1);
const decor = decorFor(props.gvr);
// Every active cluster without a metrics API: the metrics columns are dropped (the Columns menu lists them disabled).
const metricsOff = computed(() => clusters.states.length > 0 && clusters.states.every(s => s.metrics === 'absent'));
// Pods: the VPA column shows only while some active cluster has a pod whose requests a VPA set (installed-but-unused stays hidden).
const vpaOff = computed(() => props.gvr === 'v1/pods' && !clusters.states.some(s => s.vpa));
const plan = computed(() =>
    planColumns(handle.columns.value, {
        gvr: props.gvr,
        showCluster: showCluster.value,
        layout: settings.layout(props.gvr),
        decor,
        metricsOff: metricsOff.value,
        vpaOff: vpaOff.value
    })
);
// Pods: the VPA list (a handful of rows, watched by the agent only while subscribed) colors the VPA tags by the VPA's status.
// Subscribed only while the VPA column is on screen.
const vpaWant = computed(() => {
    if (props.gvr !== 'v1/pods' || !plan.value.cols.some(c => c.kind === 'vpa')) return '';
    const g = resolveKind(kinds.value, 'VerticalPodAutoscaler', 'autoscaling.k8s.io')?.gvr;
    return g ? vpaWantKey(g, clusters.activeIds) : '';
});
const vpaIndex = useVpaIndex(vpaWant);

// Usage is polled by the agent only while this page needs it: a metrics column on screen or a sort by one (sorting needs a
// value for every row, not just the visible ones), and the tab not hidden for 30 s.
const pageVisible = usePageVisible(30_000);
const sortsMetric = computed(() => state.sort.some(s => plan.value.metricKeys.includes(s.col)));
const usageWanted = computed(() => !metricsOff.value && (plan.value.hasMetrics || sortsMetric.value) && pageVisible.value);
watch(usageWanted, v => handle.update({ usage: v }), { immediate: true });
// The nodes pod counts are scanned by the agent only while this page shows the Pods column or sorts by it. Until the columns
// arrive the plan is empty, so the subscribe-time guess stands (otherwise the demand would close and reopen on every mount).
const countsWanted = computed(
    () =>
        props.gvr === NODES_GVR &&
        (handle.columns.value ? plan.value.cols.some(c => c.key === 'pods') || state.sort.some(s => s.col === 'pods') : countsGuess) &&
        pageVisible.value
);
watch(countsWanted, v => handle.update({ counts: v }), { immediate: true });
const metricTags = computed(() =>
    usageWanted.value
        ? clusters.states
              .filter(s => s.metrics && s.metrics !== 'ok')
              .map(s => ({
                  id: s.id,
                  text: `${clusters.displayName(s.id)} · ${s.metrics === 'absent' ? 'no metrics' : s.metrics === 'forbidden' ? 'metrics not allowed' : 'metrics unavailable'}`,
                  title: s.metricsMessage ?? ''
              }))
        : []
);
const unavailable = computed(() => handle.columns.value !== null && handle.columns.value.length === 0);
/** The agent refused the list (RBAC), as opposed to no selected cluster serving the type. */
const refused = computed(() => handle.error.value?.code === 'forbidden');
const canElevate = computed(() => clusters.states.some(s => !s.elevated && !!clusters.writeContextOf(s.id)));

// A computed, so a kinds reload (which namespacesOf reads) with the same filter does not reset the selection.
const nsFilter = computed(() => table.namespacesOf(props.gvr));
const filtered = computed(() => isFiltered(state, nsFilter.value));
const summary = computed(() => {
    const n = clusters.activeIds.length;
    const scope = isPhone.value ? '' : ` in ${n} cluster${n === 1 ? '' : 's'}`;
    if (podsAll) {
        const base = `${formatCount(podsAll.total.value)}${scope}`;
        return filtered.value ? `${base} · ${formatCount(handle.total.value)} match` : base;
    }
    return filtered.value ? `${formatCount(handle.total.value)} match` : `${formatCount(handle.total.value)}${scope}`;
});

const syncTags = computed(() =>
    clusters.states.map(s => {
        const readName = clusters.nameById.get(s.id) ?? s.id;
        // An elevated cluster's chip names the context it runs as, in the warning tone (no separate chip).
        const elevated = s.elevated === true;
        const writeCtx = clusters.writeContextOf(s.id);
        const name = elevated && writeCtx ? writeCtx : readName;
        const syncing = s.phase === 'syncing' || s.phase === 'connecting';
        // Pods have synced, but this kind's list is still arriving (a big Secrets list, or right after an elevate).
        const kl = s.phase === 'ready' && kindLoading(s, props.gvr);
        const text = kl
            ? `loading ${title.value.toLowerCase()}…`
            : s.phase === 'ready'
              ? 'synced'
              : syncing
                ? `${s.phase} · ${formatCount(s.synced)} rows`
                : s.phase;
        const sw = clusters.switching(s.id);
        const tone = sw
            ? 'warning'
            : kl
              ? 'warning'
              : s.phase === 'ready'
                ? elevated
                    ? 'warning'
                    : ''
                : s.phase === 'unreachable' || s.phase === 'auth-required'
                  ? 'danger'
                  : 'warning';
        return {
            id: s.id,
            name,
            text: sw ? `${sw}…` : text,
            tone,
            busy: !!sw,
            color: phaseColor(kl ? 'syncing' : s.phase),
            title: [
                sw === 'elevating'
                    ? `Elevating to ${writeCtx}: checking the link, then reloading this cluster's data`
                    : sw === 'reverting'
                      ? `Reverting to ${readName}: reloading this cluster's data`
                      : '',
                kl ? `${title.value} are still loading from this cluster` : '',
                elevated ? `Elevated: running as ${name} instead of ${readName}` : '',
                s.message ?? ''
            ]
                .filter(Boolean)
                .join('\n'),
            elevated
        };
    })
);

// Words are lowercased in the sentence; metric labels (%CPU/L, MEM) are names and stay as they are.
const sortName = (label: string) => (/^[%A-Z/]+$/.test(label) ? label : label.toLowerCase());
const colLabel = (key: string) => plan.value.all.find(c => c.key === key)?.label ?? key;
const sortLabel = computed(() =>
    state.sort.length
        ? 'Sorted by ' + state.sort.map(s => sortName(colLabel(s.col)) + (s.desc ? ' (desc)' : '')).join(', then ')
        : hasTone.value
          ? 'Sorted by status, then name'
          : 'Default order'
);

// ---- selection → bulk bar; focused row → drawer actions elsewhere ----
const selected = computed<ObjectRef[]>(() => [...state.selected.values()]);
// Bulk actions across clusters are desktop-only: too easy to fat-finger on a phone.
const crossCluster = computed(() => isPhone.value && new Set(selected.value.map(r => r.cluster)).size > 1);
watch(
    () => [state.text, nsFilter.value, state.tones, state.nodes, state.sort],
    () => table.resetInteraction(props.gvr)
);
// A row key's action (Ctrl+D, r, Shift+F) is a one-shot request: never replay it after leaving this type.
keyAction.value = null;
watch(
    () => props.gvr,
    () => (keyAction.value = null)
);
onBeforeUnmount(() => (keyAction.value = null));
function onKeyActionEnd() {
    keyAction.value = null;
}
function onKeyActionDone() {
    keyAction.value = null;
    table.clearSelection(props.gvr);
}

// ---- column layout: widths saved once per resize, visibility from the Columns menu ----
let saveTimer: ReturnType<typeof setTimeout> | undefined;
function saveWidth(key: string, width: number) {
    const cur = settings.layout(props.gvr);
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => void settings.saveLayout(props.gvr, { ...cur, widths: { ...cur.widths, [key]: width } }).catch(() => {}), 150);
}
function toggleColumn(key: string) {
    const cur = settings.layout(props.gvr);
    const hidden = new Set(cur.hidden ?? []);
    const shown = new Set(cur.shown ?? []);
    if (plan.value.visibleKeys.has(key)) {
        hidden.add(key);
        shown.delete(key);
    } else {
        hidden.delete(key);
        if (plan.value.defaultHidden.has(key)) shown.add(key); // a default-hidden column is shown by listing it, not by un-hiding it
    }
    void settings.saveLayout(props.gvr, { ...cur, hidden: [...hidden], shown: [...shown] }).catch(() => {});
}
function resetLayout() {
    void settings.saveLayout(props.gvr, {}).catch(() => {});
}
const colsOpen = ref(false);
const clOpen = ref(false);
/** The worst state amongst the selected clusters, for the one dot on the clusters button. */
const worst = computed(() => {
    const tones = syncTags.value.map(t => t.tone);
    if (tones.includes('danger')) return { color: 'var(--danger)', label: 'at least one is unreachable or needs sign-in' };
    if (tones.includes('warning') || metricTags.value.length) return { color: 'var(--warning)', label: 'not all are synced and normal' };
    return { color: 'var(--success)', label: 'all synced' };
});

// The cluster chips sit in the title line when they fit there; otherwise (a phone, or many clusters) the one button stands in.
// .clfit takes the line's leftover width whatever it holds (flex-basis 0, or the button's width when collapsed), so swapping
// chips and button never changes the width it is measured against. Collapsed, the chips stay rendered but hidden at their row
// width, so the observer sees when they would fit again.
const h1El = ref<HTMLElement | null>(null);
const fitEl = ref<HTMLElement | null>(null);
const tagsEl = ref<HTMLElement | null>(null);
const clCollapsed = ref(false);
function measureClusters() {
    const fit = fitEl.value;
    const tags = tagsEl.value;
    // open, the chips are a column in the dropdown: keep the button until it closes (closing resizes them and re-measures)
    if (!fit || !tags || !h1El.value || clOpen.value) return;
    const f = fit.getBoundingClientRect();
    const h = h1El.value.getBoundingClientRect();
    // only beside the title: a button that wrapped below it has a whole line, which the chips would not get
    const onTitleLine = f.top < h.bottom && h.top < f.bottom;
    clCollapsed.value = !onTitleLine || tags.getBoundingClientRect().width > f.width + 0.5;
}
const clRo = typeof ResizeObserver === 'function' ? new ResizeObserver(measureClusters) : null;
watch(
    [fitEl, tagsEl],
    ([f, t]) => {
        clRo?.disconnect();
        if (f) clRo?.observe(f);
        if (t) clRo?.observe(t);
    },
    { flush: 'post' }
);
onBeforeUnmount(() => clRo?.disconnect());
function onClustersEsc(e: KeyboardEvent) {
    if (!clOpen.value) return;
    e.stopPropagation();
    clOpen.value = false;
}

function star() {
    void settings.toggleStarred(props.gvr).catch(e => ui.toast('danger', String(e)));
}
</script>

<template>
    <main class="page">
        <!-- Short and wide (a phone on its side): no title line; the filter's placeholder names the type. -->
        <div v-if="!compact" class="head">
            <h1 ref="h1El">{{ title }}</h1>
            <button
                class="btn ghost sm starbtn"
                type="button"
                :aria-pressed="starred"
                :aria-label="starred ? `Unstar ${title}` : `Star ${title}`"
                :title="starred ? 'Unstar this type' : 'Star this type'"
                data-testid="star"
                @click="star"
            >
                <svg
                    width="14"
                    height="14"
                    viewBox="0 0 16 16"
                    :fill="starred ? 'currentColor' : 'none'"
                    stroke="currentColor"
                    stroke-width="1.5"
                    aria-hidden="true"
                >
                    <path d="M8 1.8l1.9 4 4.3.5-3.2 3 .9 4.3L8 11.4 4.1 13.6 5 9.3l-3.2-3 4.3-.5z" />
                </svg>
            </button>
            <span class="muted summary">{{ summary }}</span>
            <div v-if="!syncTags.length" class="grow"></div>
            <!-- The selected clusters' chips, in this line when they fit. When not, one button: how many, and a dot in the color of
                 the worst state; the chips drop down from it. -->
            <div v-if="syncTags.length" ref="fitEl" class="clfit" :class="{ collapsed: clCollapsed }" @keydown.esc="onClustersEsc">
                <template v-if="clCollapsed">
                    <button
                        class="btn sm clbtn"
                        type="button"
                        :aria-expanded="clOpen"
                        aria-haspopup="dialog"
                        :aria-label="`${syncTags.length} cluster${syncTags.length === 1 ? '' : 's'}: ${worst.label}`"
                        :title="`${syncTags.length} cluster${syncTags.length === 1 ? '' : 's'}: ${worst.label}`"
                        data-testid="clusters-status"
                        @click="clOpen = !clOpen"
                    >
                        <span class="dot" :style="{ background: worst.color }"></span>{{ syncTags.length }}
                        <svg width="10" height="10" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
                            <path d="M4 6l4 4 4-4" />
                        </svg>
                    </button>
                    <div v-if="clOpen" class="back" @mousedown="clOpen = false"></div>
                </template>
                <!-- One set of chips: inline, the dropdown, or hidden at its row width (measured) while collapsed and closed. -->
                <div
                    ref="tagsEl"
                    class="cltags"
                    :class="clCollapsed ? (clOpen ? 'floating clmenu' : 'clmeasure') : ''"
                    :role="clCollapsed && clOpen ? 'dialog' : undefined"
                    :aria-label="clCollapsed && clOpen ? 'Clusters' : undefined"
                    data-testid="clusters-status-menu"
                >
                    <span v-for="t in metricTags" :key="'m' + t.id" class="tag sync warning" :title="t.title" data-testid="metrics-tag">{{
                        t.text
                    }}</span>
                    <ClusterElevateMenu
                        v-for="t in syncTags"
                        :id="t.id"
                        :key="t.id"
                        class="tag sync"
                        :class="t.tone"
                        :title="t.title"
                        :data-testid="t.elevated ? 'elevated-tag' : `sync-${t.id}`"
                        :aria-busy="t.busy || undefined"
                        ><BusySpinner v-if="t.busy" /><span v-else class="dot" :style="{ background: t.color }"></span>{{ t.name }}
                        {{ t.text }}</ClusterElevateMenu
                    >
                </div>
            </div>
            <div class="colwrap opt" @keydown.esc.stop="colsOpen && (colsOpen = false)">
                <button class="btn" type="button" :aria-expanded="colsOpen" aria-haspopup="dialog" @click="colsOpen = !colsOpen">Columns</button>
                <template v-if="colsOpen">
                    <div class="back" @mousedown="colsOpen = false"></div>
                    <div class="floating colmenu" role="dialog" aria-label="Columns">
                        <p v-if="metricsOff" class="cnote muted">CPU and memory usage need metrics-server, which is not installed.</p>
                        <label v-for="c in plan.all" :key="c.key" class="copt">
                            <input
                                class="cb"
                                type="checkbox"
                                :checked="plan.visibleKeys.has(c.key) && !c.note"
                                :disabled="!c.hideable || !!c.note"
                                @change="toggleColumn(c.key)"
                            />{{ c.label }}
                        </label>
                        <div class="cfoot"><button class="btn ghost sm" type="button" @click="resetLayout">Reset layout</button></div>
                    </div>
                </template>
            </div>
            <button class="btn primary opt" type="button" data-testid="create" @click="ui.createOpen = true">Create</button>
        </div>
        <div class="filters">
            <label class="field filter">
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
                    <circle cx="7" cy="7" r="4.5" />
                    <path d="M10.5 10.5L14 14" />
                </svg>
                <input
                    id="pods-filter"
                    v-model="state.text"
                    type="search"
                    :placeholder="`Filter ${compact ? title.toLowerCase() + ' ' : ''}by name${kind?.ips ? ' or IP' : ''}`"
                    :aria-label="`Filter ${title.toLowerCase()}`"
                    autocomplete="off"
                    spellcheck="false"
                />
                <span class="kbd">/</span>
            </label>
            <!-- No box of its own on a desktop (its children sit in the filter row); one sideways-scrolling line on a phone. -->
            <div class="frow">
                <NamespaceMenu v-if="namespaced" />
                <NodeMenu v-if="gvr === PODS_GVR" />
                <label v-for="c in hasTone ? chips : []" :key="c.key" class="chip-wrap">
                    <input
                        class="sr-only chip-input"
                        type="checkbox"
                        :checked="state.tones.includes(c.tone)"
                        @change="table.toggleTone(gvr, c.tone)"
                    />
                    <span class="chip" :class="{ on: state.tones.includes(c.tone) }">
                        <span class="dot" :style="{ background: c.color }"></span>{{ c.label }}
                        <b>{{ formatCount(counts[c.key]?.total.value ?? 0) }}</b>
                    </span>
                </label>
            </div>
            <div class="grow"></div>
            <span class="muted sortlabel">{{ sortLabel }}</span>
        </div>
        <div class="card table-card">
            <div v-if="unavailable" class="unavail" role="status" data-testid="unavailable">
                <template v-if="refused">
                    <p>You are not allowed to list <b>{{ title }}</b> on the selected clusters.</p>
                    <p class="muted">
                        {{
                            canElevate
                                ? 'Elevate a cluster (its status chip, or its Overview card) to read them as its write context.'
                                : 'Pick other clusters from the selector, or ask for list access.'
                        }}
                    </p>
                </template>
                <template v-else>
                    <p>None of the selected clusters serves <b>{{ title }}</b>.</p>
                    <p class="muted">Pick other clusters from the selector, or choose another type.</p>
                </template>
            </div>
            <ResourceTable
                v-else
                :handle="handle"
                :gvr="gvr"
                :plan="plan"
                :title="title"
                :namespaced="namespaced"
                :decor="decor"
                :vpa-index="vpaIndex"
                key-actions
                @resize="saveWidth"
            />
            <ActionBar
                v-if="keyAction && keyAction.gvr === gvr"
                :key="keyAction.seq"
                :gvr="gvr"
                :targets="keyAction.targets"
                :kind-label="title"
                variant="key"
                :run="keyAction.action"
                @done="onKeyActionDone"
                @end="onKeyActionEnd"
            />
            <div v-if="selected.length" class="bulk" role="toolbar" aria-label="Bulk actions">
                <span class="selcount">{{ selected.length }} selected</span>
                <span v-if="crossCluster" class="muted legend" data-testid="bulk-desktop-only"
                    >Bulk actions across clusters need a larger screen.</span
                >
                <ActionBar v-else :gvr="gvr" :targets="selected" :kind-label="title" variant="bar" @done="table.clearSelection(gvr)" />
                <div class="grow"></div>
                <button class="btn sm ghost" type="button" @click="table.clearSelection(gvr)">Clear</button>
                <span class="muted legend">
                    <span><span class="kbd">j</span> <span class="kbd">k</span> move</span><span><span class="kbd">x</span> select</span
                    ><span><span class="kbd">↵</span> open</span>
                </span>
            </div>
        </div>
    </main>
</template>

<style scoped>
.page {
    flex: 1 1 0;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    padding: 16px 20px 12px;
    gap: 12px;
}
.head {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
}
h1 {
    font-size: 19px;
    font-weight: 650;
    letter-spacing: -0.01em;
}
.starbtn {
    padding: 0 6px;
}
.starbtn[aria-pressed='true'] {
    color: var(--warning);
}
.summary {
    font-size: 13px;
}
.filters {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
}
.filter {
    width: 300px;
    max-width: 100%;
}
.chip-wrap {
    display: inline-flex;
    position: relative;
}
.frow {
    display: contents;
}
.sortlabel {
    font-size: 12px;
}
.unavail {
    padding: 40px 16px;
    text-align: center;
}
.unavail p {
    margin: 0 0 6px;
}
.bulk {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    flex-wrap: wrap;
}
.selcount {
    font-size: 13px;
    font-weight: 500;
}
.legend {
    font-size: 12px;
    display: flex;
    gap: 10px;
    align-items: center;
}
.colwrap {
    position: relative;
}
.clfit {
    flex: 1 1 0;
    min-width: 0;
    position: relative;
    display: flex;
    align-items: center;
    justify-content: flex-end;
}
/* collapsed it is at least the button's width, so a title line with no room for the button wraps it instead of overlapping */
.clfit.collapsed {
    flex: 1 0 auto;
}
.clbtn {
    gap: 6px;
    font-variant-numeric: tabular-nums;
}
.cltags {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
}
.cltags :deep(.sync) {
    flex: none;
}
.clmeasure {
    position: absolute;
    top: 0;
    right: 0;
    width: max-content;
    visibility: hidden;
    pointer-events: none;
}
.clmenu {
    position: absolute;
    z-index: 21;
    right: 0;
    top: calc(100% + 4px);
    /* as wide as its longest chip: the button it hangs from is far narrower than the names */
    width: max-content;
    max-width: min(360px, calc(100vw - 24px));
    max-height: min(420px, 60dvh);
    overflow: auto;
    padding: 8px;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
}
.clmenu :deep(.sync) {
    max-width: 100%;
    flex: none;
}
.back {
    position: fixed;
    inset: 0;
    z-index: 20;
}
.colmenu {
    position: absolute;
    z-index: 21;
    right: 0;
    top: 36px;
    width: 220px;
    max-height: 340px;
    overflow: auto;
    padding: 6px;
}
.copt {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 28px;
    padding: 0 6px;
    border-radius: 5px;
    font-size: 13px;
    cursor: pointer;
}
.cnote {
    margin: 2px 6px 6px;
    font-size: 12px;
    line-height: 1.35;
}
.copt:hover {
    background: var(--hover);
}
.cfoot {
    border-top: 1px solid var(--border);
    margin-top: 4px;
    padding-top: 4px;
}
@media (max-width: 899.98px) {
    .opt {
        display: none;
    }
}
@media (max-width: 639.98px) {
    .page {
        padding: 12px 12px 8px;
    }
    .filters {
        row-gap: 6px;
    }
    .filter {
        width: 100%;
    }
    /* namespace and node menus, then the status chips: one line that scrolls sideways and bleeds to the screen edges */
    .frow {
        display: flex;
        align-items: center;
        gap: 8px;
        flex: none;
        width: calc(100% + 24px);
        margin: 0 -12px;
        padding: 0 12px;
        overflow-x: auto;
        scrollbar-width: none;
        overscroll-behavior-x: contain;
    }
    .frow::-webkit-scrollbar {
        display: none;
    }
    .frow > * {
        flex: none;
    }
    .filters > .grow,
    .sortlabel {
        display: none;
    }
    .legend:not([data-testid]) {
        display: none;
    }
    .chip {
        height: 32px;
    }
}
@media (pointer: coarse) {
    .starbtn {
        min-width: 44px;
        justify-content: center;
    }
}
</style>
