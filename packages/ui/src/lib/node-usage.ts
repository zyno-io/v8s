import type { Column, MetricsAvail, ObjectRef, Row, ViewHandle, ViewQuery } from '@v8s/client';

import { computed, onBeforeUnmount, shallowRef, watch, type ComputedRef } from 'vue';

import { getAgent } from './agent.ts';
import { usageNote } from './capacity.ts';
import { formatUsage, usageBar } from './format.ts';
import { cpuText, memText, nodeLine } from './usage.ts';
import { usePageVisible } from './viewport.ts';

export const NODES_GVR = 'v1/nodes';

/** One line of a node's Overview: CPU or Memory, usage against the node's allocatable. Everything the template shows is decided here. */
export interface NodeUsageLine {
    label: 'CPU' | 'Memory';
    /** The percentage cell: `35%`, `9.7%`, `n/a` (no allocatable) or `—` (no data). */
    pct: string;
    /** The cell's classes in the usage block's language: `b ok|warn|hot` with a bar, `m` (muted) without data. */
    cls: string;
    /** The bar's fill as an inline `--p`, or undefined without a bar. */
    fill: string | undefined;
    /** `5.53 of 15.9 cores`, or `15.9 cores allocatable` without usage, or '' without allocatable. */
    amount: string;
    /** Why there is no usage figure (metrics-server missing, forbidden, …), or ''. */
    note: string;
    /** The exact figures, as the Nodes table's tooltip words them. */
    title: string;
}

const short = (v: number, per: number): string => {
    const x = v / per;
    return String(x >= 100 ? Math.round(x) : +x.toFixed(x >= 10 ? 1 : 2));
};

/**
 * The CPU and Memory lines of one node from its `v1/nodes` row (columns `cpuUse`, `cpuPctAlloc`, `cpu`, `memUse`, `memPctAlloc`,
 * `memory`), or null while there is no row. The percentage, its tiers and its bar are the Nodes table's (`formatUsage`, `usageBar`).
 */
export function nodeUsageLines(columns: readonly Column[] | null, row: Row | undefined, metrics: MetricsAvail | undefined): NodeUsageLine[] | null {
    if (!columns?.length || !row) return null;
    const num = (key: string): number | null => {
        const i = columns.findIndex(c => c.key === key);
        const v = i < 0 ? null : row[i + 2];
        return typeof v === 'number' ? v : null;
    };
    const line = (label: 'CPU' | 'Memory', keys: [string, string, string], per: number, unit: string, fmt: (n: number) => string): NodeUsageLine => {
        const used = num(keys[0]);
        const p = num(keys[1]);
        const alloc = num(keys[2]);
        const bar = usageBar('node', p);
        const text = formatUsage('permille', true, p);
        return {
            label,
            pct: p != null && p >= 0 ? text + '%' : text,
            cls: bar ? 'b ' + bar.tier : 'm',
            fill: bar ? `--p:${bar.fill}%` : undefined,
            amount:
                alloc == null
                    ? ''
                    : used == null
                      ? `${short(alloc, per)} ${unit} allocatable`
                      : `${short(used, per)} of ${short(alloc, per)} ${unit}`,
            // `metrics` is the cluster's verdict, not this node's poll: with `ok` and no figure yet (first poll pending) nothing is claimed
            note: used == null ? usageNote(metrics, 1) : '',
            title: nodeLine(label === 'CPU' ? 'CPU' : 'MEM', fmt, used, alloc, p)
        };
    };
    return [
        line('CPU', ['cpuUse', 'cpuPctAlloc', 'cpu'], 1000, 'cores', cpuText),
        line('Memory', ['memUse', 'memPctAlloc', 'memory'], 1024, 'GiB', memText)
    ];
}

const query = (t: ObjectRef): ViewQuery => ({
    clusters: [t.cluster],
    gvr: NODES_GVR,
    namespaces: [],
    text: t.name ?? '',
    filters: [{ col: 'name', op: 'eq', value: t.name ?? '' }],
    sort: []
});

/**
 * A node's usage lines for its Overview, live. The agent already computes them for the Nodes table, so this is a one-row window of a
 * `v1/nodes` view filtered to the node: no object parsing here, and the usage flag joins the cluster's one node-metrics poll (it adds
 * no request of its own). Subscribed only while `target()` is a node, and without usage while the tab is hidden or the cluster has no
 * metrics-server. Empty for other kinds, before the row arrives, and when the view fails (e.g. not allowed to list nodes).
 */
export function useNodeUsage(target: () => ObjectRef, metrics: () => MetricsAvail | undefined): ComputedRef<NodeUsageLine[]> {
    const visible = usePageVisible(30_000);
    const view = shallowRef<ViewHandle | null>(null);
    const wantUsage = () => visible.value && metrics() !== 'absent';
    watch(
        () => {
            const t = target();
            return t.gvr === NODES_GVR && t.name ? `${t.cluster}|${t.name}` : '';
        },
        key => {
            if (!key) {
                view.value?.close();
                view.value = null;
            } else if (view.value) view.value.update({ query: query(target()), window: { offset: 0, limit: 1 } });
            else view.value = getAgent().subscribeView(query(target()), { offset: 0, limit: 1 }, { usage: wantUsage() });
        },
        { immediate: true }
    );
    watch(wantUsage, u => view.value?.update({ usage: u }));
    onBeforeUnmount(() => view.value?.close());
    return computed(() => {
        const h = view.value;
        if (!h || h.error.value) return [];
        void h.version.value;
        const id = h.ids[0];
        return nodeUsageLines(h.columns.value, id === undefined ? undefined : h.rows.get(id), metrics()) ?? [];
    });
}
