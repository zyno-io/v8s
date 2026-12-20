<script setup lang="ts">
import { ProblemsGVR } from '@v8s/client';
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';

import type { GroupBy } from '@/lib/problems.ts';
import type { SelectOption } from '@/lib/smart-select.ts';

import NamespaceMenu from '@/components/NamespaceMenu.vue';
import ProblemsChips from '@/components/ProblemsChips.vue';
import ProblemsList from '@/components/ProblemsList.vue';
import ProblemsPresets from '@/components/ProblemsPresets.vue';
import SmartSelect from '@/components/SmartSelect.vue';
import { formatCount } from '@/lib/format.ts';
import { errorText } from '@/lib/mutations.ts';
import { useProblemsView } from '@/lib/problems-view.ts';
import { AGGREGATE_CAP, classPatch, familyChips, SEVERITY_FILTERS } from '@/lib/problems.ts';
import { isPhone, isShort } from '@/lib/viewport.ts';
import { useClustersStore } from '@/stores/clusters.ts';
import { useProblemsStore } from '@/stores/problems.ts';
import { useSettingsStore } from '@/stores/settings.ts';
import { useTableStore } from '@/stores/table.ts';
import { useUiStore } from '@/stores/ui.ts';

const store = useProblemsStore();
const clusters = useClustersStore();
const settings = useSettingsStore();
const table = useTableStore();
const ui = useUiStore();
const view = useProblemsView();

onMounted(() => (table.currentGvr = ProblemsGVR));
onBeforeUnmount(() => {
    if (table.currentGvr === ProblemsGVR) table.currentGvr = '';
});

/** Short and wide (a phone on its side): no title line, and the phone's controls even where the table still fits. */
const compact = isShort;
/** The phone's head: short severity labels, and one View options button in place of the row of controls. */
const touch = computed(() => isPhone.value || isShort.value);
const chips = computed(() => familyChips(view.classes.value?.classes ?? [], clusters.activeIds, store.showAcked));
const summary = computed(() => {
    const n = clusters.activeIds.length;
    const t = view.totals.value;
    const scope = touch.value ? '' : ` in ${n} cluster${n === 1 ? '' : 's'}`;
    // On a phone the count shares a line with the title and the severity control; the acknowledged count is in the options sheet.
    const hidden = t.acked && !store.showAcked && !touch.value ? ` · ${formatCount(t.acked)} acknowledged hidden` : '';
    return `${formatCount(t.shown)}${scope}${hidden}`;
});

// One notice per cluster is fine on a desktop; on a phone three of them would push the list off the first screen, so they fold
// into one line that dismisses them all.
const notices = computed(() => {
    const u = view.unavailable.value;
    if (!touch.value || u.length < 2) return u;
    return [
        { cluster: '', keys: u.flatMap(x => x.keys), text: `Some checks are unavailable in ${u.length} clusters (no permission to list their kinds)` }
    ];
});

// Phone: grouping, order, presets and the acknowledged switch live in a bottom sheet behind one button, so the first screen is
// the title, the search, the family chips and then the list.
const optionsOpen = ref(false);
const optionsBtn = ref<HTMLButtonElement | null>(null);
const optionsEl = ref<HTMLElement | null>(null);
const optionsOn = computed(() => Number(store.showAcked) + Number(grouping.value !== 'none') + Number(store.oldest && !view.aggregateActive.value));
function closeOptions() {
    optionsOpen.value = false;
    optionsBtn.value?.focus();
}
watch(optionsOpen, async o => {
    if (!o) return;
    await nextTick();
    optionsEl.value?.querySelector<HTMLElement>('button')?.focus();
});
watch(touch, p => !p && (optionsOpen.value = false));

async function setClass(cls: string, on: boolean) {
    try {
        await settings.patch(classPatch({ [cls]: on }));
    } catch (e) {
        ui.toast('danger', `Could not change ${cls}: ${errorText(e)}`);
    }
    await view.reloadClasses();
}

const groupOptions: { id: GroupBy; label: string }[] = [
    { id: 'none', label: 'No grouping' },
    { id: 'class', label: 'Class' },
    { id: 'cluster', label: 'Cluster' },
    { id: 'namespace', label: 'Namespace' }
];
// "Merge across clusters" (one row for the same problem on several clusters) is a way of grouping too, and it excludes
// the others, so it lives in the same menu.
const MERGE = 'merge';
const mergeUnavailable = computed(() => clusters.activeIds.length < 2 || view.aggregateBlocked.value);
const groupChoices = computed<SelectOption<string>[]>(() => [
    ...groupOptions.map(g => ({
        value: g.id as string,
        label: g.id === 'none' ? g.label : 'Group: ' + g.label.toLowerCase(),
        disabled: g.id === 'namespace' && view.namespaceTooMany.value
    })),
    {
        value: MERGE,
        label: 'Merge across clusters',
        disabled: mergeUnavailable.value,
        title: view.aggregateBlocked.value
            ? `Needs ${formatCount(AGGREGATE_CAP)} problems or fewer`
            : 'One row for the same problem on several clusters',
        testid: 'aggregate'
    }
]);
const ORDER_OPTIONS = [
    { value: false, label: 'Newest change first' },
    { value: true, label: 'Oldest first' }
];
const grouping = computed<string>({
    get: () => (store.aggregate ? MERGE : store.groupBy),
    set: v => {
        if (v === MERGE) {
            store.groupBy = 'none';
            store.aggregate = true;
        } else {
            store.aggregate = false;
            store.groupBy = v as GroupBy;
        }
    }
});
</script>

<template>
    <main class="page">
        <div class="head" :class="{ compact }">
            <h1>Problems</h1>
            <span class="muted summary" aria-live="polite" data-testid="problems-summary">{{ summary }}</span>
            <div class="grow"></div>
            <div v-if="!compact" class="seg" role="group" aria-label="Severity">
                <button
                    v-for="s in SEVERITY_FILTERS"
                    :key="s.id"
                    type="button"
                    :class="{ on: store.severity === s.id }"
                    :aria-pressed="store.severity === s.id"
                    :data-testid="`sev-${s.id}`"
                    @click="store.severity = s.id"
                >
                    {{ touch ? (s.short ?? s.label) : s.label }}
                </button>
            </div>
            <template v-if="!touch">
                <ProblemsPresets :classes="view.classes.value?.classes ?? []" @changed="view.reloadClasses()" />
                <label class="sel opt">
                    <span class="sr-only">Group by</span>
                    <SmartSelect v-model="grouping" :options="groupChoices" aria-label="Group by" data-testid="group-by" />
                </label>
                <label class="sel opt">
                    <span class="sr-only">Order</span>
                    <SmartSelect v-model="store.oldest" :options="ORDER_OPTIONS" aria-label="Order" :disabled="view.aggregateActive.value" />
                </label>
            </template>
        </div>
        <div class="filters">
            <!-- Short and wide (a phone on its side): no title line; severity sits in front of the search. -->
            <div v-if="compact" class="seg" role="group" aria-label="Severity">
                <button
                    v-for="s in SEVERITY_FILTERS"
                    :key="s.id"
                    type="button"
                    :class="{ on: store.severity === s.id }"
                    :aria-pressed="store.severity === s.id"
                    :data-testid="`sev-${s.id}`"
                    @click="store.severity = s.id"
                >
                    {{ touch ? (s.short ?? s.label) : s.label }}
                </button>
            </div>
            <label class="field filter">
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
                    <circle cx="7" cy="7" r="4.5" />
                    <path d="M10.5 10.5L14 14" />
                </svg>
                <input
                    id="pods-filter"
                    v-model="store.text"
                    type="search"
                    placeholder="Search by object name or kind"
                    aria-label="Search problems by object name or kind"
                    autocomplete="off"
                    spellcheck="false"
                />
                <span class="kbd">/</span>
            </label>
            <button
                v-if="touch"
                ref="optionsBtn"
                class="btn obtn"
                type="button"
                aria-haspopup="dialog"
                :aria-expanded="optionsOpen"
                :aria-label="optionsOn ? `View options (${optionsOn} set)` : 'View options'"
                data-testid="problems-options"
                @click="optionsOpen = true"
            >
                <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
                    <path d="M2 4.5h12M4.5 8h7M6.5 11.5h3" />
                </svg>
                <span v-if="optionsOn" class="odot" aria-hidden="true"></span>
            </button>
            <button
                v-else
                class="chip ackt"
                type="button"
                :aria-pressed="store.showAcked"
                title="Also list problems you have acknowledged"
                data-testid="show-acked"
                @click="store.showAcked = !store.showAcked"
            >
                Acknowledged
            </button>
            <div class="chips" role="group" aria-label="Problem families">
                <ProblemsChips :chips="chips" :selected="store.families" @toggle="store.toggleFamily" @set-class="setClass" />
            </div>
        </div>
        <div v-if="view.aggregateBlocked.value" class="notice warn" role="status">
            Cross-cluster aggregation is limited to {{ formatCount(AGGREGATE_CAP) }} problems; narrow the filters to use it.
        </div>
        <div v-if="store.groupBy === 'namespace' && view.namespaceTooMany.value" class="notice warn" role="status">
            Too many namespaces to group by (more than 100); choose a namespace filter first.
        </div>
        <div v-for="u in notices" :key="u.cluster" class="notice warn" role="status" data-testid="problems-unavailable">
            <span class="ntext">{{ u.text }}</span>
            <button class="btn sm ghost" type="button" :aria-label="`Dismiss: ${u.text}`" @click="store.dismiss(u.keys)">Dismiss</button>
        </div>
        <div v-if="view.classesError.value" class="notice danger" role="alert">Could not load problem classes: {{ view.classesError.value }}</div>
        <div class="card table-card">
            <ProblemsList :view="view" />
        </div>
        <template v-if="touch && optionsOpen">
            <div class="scrim" @click="closeOptions"></div>
            <div
                ref="optionsEl"
                class="floating osheet"
                role="dialog"
                aria-label="View options"
                data-testid="problems-options-sheet"
                @keydown.esc.stop="closeOptions"
            >
                <div class="orow">
                    <h2>View options</h2>
                    <button class="btn" type="button" @click="closeOptions">Done</button>
                </div>
                <div class="orow">
                    <span
                        >Acknowledged problems<span v-if="view.totals.value.acked" class="muted">
                            · {{ formatCount(view.totals.value.acked) }}</span
                        ></span
                    >
                    <button
                        class="chip ackt"
                        type="button"
                        :aria-pressed="store.showAcked"
                        data-testid="show-acked"
                        @click="store.showAcked = !store.showAcked"
                    >
                        {{ store.showAcked ? 'Shown' : 'Hidden' }}
                    </button>
                </div>
                <div class="orow">
                    <span>Group</span>
                    <SmartSelect v-model="grouping" :options="groupChoices" aria-label="Group by" data-testid="group-by" />
                </div>
                <div class="orow">
                    <span>Order</span>
                    <SmartSelect v-model="store.oldest" :options="ORDER_OPTIONS" aria-label="Order" :disabled="view.aggregateActive.value" />
                </div>
                <div class="orow">
                    <span>Class presets</span>
                    <ProblemsPresets :classes="view.classes.value?.classes ?? []" @changed="view.reloadClasses()" />
                </div>
            </div>
        </template>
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
.head,
.filters {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
}
.head {
    gap: 12px;
}
h1 {
    font-size: 19px;
    font-weight: 650;
    letter-spacing: -0.01em;
}
.summary {
    font-size: 13px;
}
.ntext {
    flex: 1 1 0;
    min-width: 0;
}
.filter {
    width: 300px;
    max-width: 100%;
}
.chips {
    /* one line that scrolls sideways (like the Policies tabs); it takes the rest of the filter row, or a
       line of its own when that is too narrow */
    flex: 1 1 360px;
    min-width: 0;
    display: flex;
    gap: 8px;
    align-items: center;
    overflow-x: auto;
    padding-bottom: 2px;
}
.chk {
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: 13px;
    color: var(--text2);
    cursor: pointer;
}
.seg {
    display: inline-flex;
    box-shadow: var(--rest);
    border-radius: 8px;
}
.seg button {
    height: 32px;
    padding: 0 10px;
    border: 1px solid var(--bstrong);
    margin-left: -1px;
    background: var(--surface);
    color: var(--text2);
    font-family: inherit;
    font-size: 13px;
    font-weight: 500;
    cursor: pointer;
}
.seg button:first-child {
    border-radius: 8px 0 0 8px;
    margin-left: 0;
}
.seg button:last-child {
    border-radius: 0 8px 8px 0;
}
.seg button.on {
    background: var(--s3);
    color: var(--text);
}
@media (pointer: coarse) {
    .seg button {
        min-height: 44px;
    }
}
/* The touch head (a phone, or any short and wide screen): View options and its sheet. */
.head.compact {
    display: none;
}
.obtn {
    position: relative;
    flex: none;
    width: 44px;
    padding: 0;
    justify-content: center;
}
.odot {
    position: absolute;
    top: 7px;
    right: 7px;
    width: 8px;
    height: 8px;
    border-radius: 4px;
    background: var(--accent);
}
.scrim {
    position: fixed;
    inset: 0;
    z-index: 29;
    background: rgba(12, 13, 16, 0.35);
}
.osheet {
    position: fixed;
    left: var(--nav-l);
    right: 0;
    bottom: 0;
    z-index: 30;
    max-height: 80vh;
    overflow: auto;
    padding: 12px 14px calc(16px + env(safe-area-inset-bottom, 0px));
    border-radius: 14px 14px 0 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
}
.osheet h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 650;
}
.orow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 44px;
    font-size: 14px;
}
@media (max-width: 899.98px) and (max-height: 480px) and (orientation: landscape) {
    .page {
        gap: 8px;
        padding-top: 10px;
    }
    .seg {
        flex: none;
    }
    .filter {
        flex: 1 1 0;
        width: auto;
        min-width: 0;
    }
    .chips {
        flex: none;
        flex-wrap: nowrap;
        overflow-x: auto;
        scrollbar-width: none;
    }
    .chips::-webkit-scrollbar {
        display: none;
    }
}
@media (max-width: 639.98px) {
    .page {
        padding: 12px 0 0;
        gap: 10px;
    }
    .head,
    .filters {
        padding: 0 14px;
    }
    .head {
        gap: 8px;
        flex-wrap: nowrap;
    }
    .summary {
        white-space: nowrap;
    }
    /* title and count on the left, severity on the right, one line */
    .seg {
        flex: none;
    }
    .seg button {
        height: 44px;
        min-width: 44px;
        padding: 0 11px;
        text-align: center;
    }
    .filters {
        row-gap: 6px;
    }
    .filter {
        flex: 1 1 0;
        width: auto;
        min-width: 0;
    }
    .chips {
        flex: none;
        flex-wrap: nowrap;
        overflow-x: auto;
        /* bleeds to the screen edges so a cut-off chip reads as "scroll me", and the row ends on the last chip's padding */
        width: calc(100% + 28px);
        margin: 0 -14px;
        padding: 4px 14px;
        scrollbar-width: none;
        overscroll-behavior-x: contain;
    }
    .chips::-webkit-scrollbar {
        display: none;
    }
    .notice {
        margin: 0 14px;
        align-items: center;
        padding: 4px 4px 4px 12px;
        font-size: 12px;
    }
    .table-card {
        border-radius: 0;
        border-left: 0;
        border-right: 0;
    }
}
</style>
