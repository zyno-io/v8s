import type { Column, Row } from '@v8s/client';

import { describe, expect, it } from 'vitest';

import { nodeUsageLines } from '../src/lib/node-usage.ts';

const KEYS = ['cpuUse', 'cpuPctAlloc', 'cpu', 'memUse', 'memPctAlloc', 'memory'];
const COLS: Column[] = [
    { key: 'cluster', type: 'dict', label: 'Cluster' },
    { key: 'name', type: 'str', label: 'Name' },
    ...KEYS.map(key => ({ key, type: 'int' as const, label: key }))
];
/** A wire row: id, version, then one cell per column. */
const row = (...cells: (number | null)[]): Row => [1, 1, 'c', 'node-1', ...cells] as Row;

describe('nodeUsageLines', () => {
    it('is null without a schema or a row', () => {
        expect(nodeUsageLines(null, row(1, 1, 1, 1, 1, 1), 'ok')).toBeNull();
        expect(nodeUsageLines(COLS, undefined, 'ok')).toBeNull();
    });

    it('shows usage against allocatable with the Nodes table tiers: green below 70 %, amber from 70 %, red from 90 %', () => {
        const [cpu, mem] = nodeUsageLines(COLS, row(5527, 348, 15890, 29491, 907, 31744), 'ok')!;
        expect(cpu).toMatchObject({ label: 'CPU', pct: '35%', cls: 'b ok', fill: '--p:34.8%', amount: '5.53 of 15.9 cores', note: '' });
        expect(cpu.title).toBe('CPU 5527m (5.53 cores) used · 35% of 15890m (15.89 cores) allocatable');
        expect(mem).toMatchObject({ label: 'Memory', pct: '91%', cls: 'b hot', fill: '--p:90.7%', amount: '28.8 of 31 GiB' });
        expect(nodeUsageLines(COLS, row(11956, 752, 15890, 100, 3, 31744), 'ok')!.map(l => [l.pct, l.cls])).toEqual([
            ['75%', 'b warn'],
            ['0.3%', 'b ok']
        ]);
    });

    it('caps the bar at a full cell above 100 %', () => {
        expect(nodeUsageLines(COLS, row(20000, 1259, 15890, 1, 0, 31744), 'ok')![0]).toMatchObject({ pct: '126%', cls: 'b hot', fill: '--p:100%' });
    });

    it('without metrics: a muted dash, the allocatable alone and why', () => {
        const absent = nodeUsageLines(COLS, row(null, null, 15890, null, null, 31744), 'absent')!;
        expect(absent[0]).toMatchObject({
            pct: '—',
            cls: 'm',
            fill: undefined,
            amount: '15.9 cores allocatable',
            note: 'usage: metrics-server not installed'
        });
        expect(absent[1]).toMatchObject({ pct: '—', amount: '31 GiB allocatable' });
        expect(nodeUsageLines(COLS, row(null, null, 15890, null, null, 31744), 'forbidden')![0].note).toBe('usage: metrics not allowed');
        // the cluster's metrics work but this row has no figure (the node poll has not answered yet): a dash, no claim about why
        expect(nodeUsageLines(COLS, row(null, null, 15890, null, null, 31744), 'ok')![0].note).toBe('');
        expect(nodeUsageLines(COLS, row(null, null, 15890, null, null, 31744), undefined)![0].note).toBe('');
    });

    it('a node without allocatable: n/a, no bar, no amount', () => {
        expect(nodeUsageLines(COLS, row(500, -1, null, 2048, -1, null), 'ok')![0]).toMatchObject({
            pct: 'n/a',
            cls: 'm',
            fill: undefined,
            amount: '',
            note: ''
        });
    });
});
