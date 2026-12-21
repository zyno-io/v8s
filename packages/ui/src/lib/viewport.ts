import { onBeforeUnmount, shallowRef } from 'vue';

const mq = typeof matchMedia === 'function' ? matchMedia('(max-width: 639.98px)') : null;

/** True below 640px: fixed 72px cards and a ±60 row window instead of 32px rows and ±1000. */
export const isPhone = shallowRef(mq?.matches ?? false);
mq?.addEventListener('change', e => {
    isPhone.value = e.matches;
});

const mqNarrow = typeof matchMedia === 'function' ? matchMedia('(max-width: 899.98px)') : null;

/** True below 900px, where the sidebar is hidden and the brand mark opens the navigation menu (NavMenu). */
export const isNarrow = shallowRef(mqNarrow?.matches ?? false);
mqNarrow?.addEventListener('change', e => {
    isNarrow.value = e.matches;
});

const mqShort = typeof matchMedia === 'function' ? matchMedia('(max-width: 899.98px) and (max-height: 480px) and (orientation: landscape)') : null;

/** True on a short, wide screen below the sidebar's width (a phone on its side, a folded foldable in landscape): pages drop
 *  their title line to leave the height to rows. */
export const isShort = shallowRef(mqShort?.matches ?? false);
mqShort?.addEventListener('change', e => {
    isShort.value = e.matches;
});

// --kb: how much of the bottom of the window the soft keyboard covers. iOS does not resize the page for the keyboard, so
// anything fixed to the bottom edge (the detail page, a docked shell) would end underneath it.
const vv = typeof window !== 'undefined' ? window.visualViewport : null;
if (vv) {
    let last = 0;
    const sync = () => {
        const cover = vv.scale > 1.01 ? 0 : Math.round(window.innerHeight - vv.height - vv.offsetTop);
        const kb = cover > 80 ? cover : 0;
        if (kb === last) return;
        last = kb;
        document.documentElement.style.setProperty('--kb', `${kb}px`);
    };
    vv.addEventListener('resize', sync);
    vv.addEventListener('scroll', sync);
}

export const ROW_H_DESKTOP = 32;
export const ROW_H_PHONE = 72;
export const WINDOW_PAD_DESKTOP = 1000;
export const WINDOW_PAD_PHONE = 60;

export const rowHeight = () => (isPhone.value ? ROW_H_PHONE : ROW_H_DESKTOP);
export const windowPad = () => (isPhone.value ? WINDOW_PAD_PHONE : WINDOW_PAD_DESKTOP);

/**
 * False once the tab has been hidden for `graceMs`, true again the moment it is shown. Polling that only matters to a visible
 * page (metrics.k8s.io usage) hangs off it, so a tab left in the background stops costing the cluster anything.
 */
export function usePageVisible(graceMs = 30_000) {
    const visible = shallowRef(typeof document === 'undefined' || !document.hidden);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onChange = () => {
        clearTimeout(timer);
        if (!document.hidden) visible.value = true;
        else timer = setTimeout(() => (visible.value = false), graceMs);
    };
    if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', onChange);
        onBeforeUnmount(() => {
            clearTimeout(timer);
            document.removeEventListener('visibilitychange', onChange);
        });
    }
    return visible;
}
