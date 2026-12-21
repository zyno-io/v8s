<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { useRoute } from 'vue-router';

import SideNav from '@/components/SideNav.vue';
import { getAgent } from '@/lib/agent.ts';
import { updateStatus, versionTitle } from '@/lib/update.ts';
import { isNarrow } from '@/lib/viewport.ts';
import { useUiStore } from '@/stores/ui.ts';

// Navigation below 900px, where the sidebar is hidden: the brand mark in the top bar drops this menu down. It holds the whole
// sidebar (starred types and Problems first), the theme and the version. Clusters, search and the problems count are in the
// top bar itself, so there is no bar along the bottom taking rows from the list.

const route = useRoute();
const ui = useUiStore();
const agentInfo = getAgent().agentInfo;
const updateHref = computed(() => (updateStatus.value?.url?.startsWith('https://') ? updateStatus.value.url : ''));
const el = ref<HTMLElement | null>(null);

function close() {
    ui.menuOpen = false;
    document.querySelector<HTMLElement>('[data-testid=nav-menu-btn]')?.focus();
}
// Any navigation closes the menu, and so does growing past the width where the sidebar takes over.
watch(
    () => route.fullPath,
    () => (ui.menuOpen = false)
);
watch(isNarrow, n => !n && (ui.menuOpen = false));
watch(
    () => ui.menuOpen,
    async o => {
        if (!o) return;
        await nextTick();
        el.value?.querySelector<HTMLElement>('a, button')?.focus();
    }
);
</script>

<template>
    <template v-if="ui.menuOpen && isNarrow">
        <div class="scrim" @click="close"></div>
        <div ref="el" class="menu floating" role="dialog" aria-label="Menu" data-testid="nav-menu" @keydown.esc.stop="close">
            <div class="mrow">
                <p class="muted ver" data-testid="sheet-version">
                    {{ versionTitle(agentInfo?.version)
                    }}<template v-if="updateStatus?.latest">
                        ·
                        <a v-if="updateHref" :href="updateHref" target="_blank" rel="noopener noreferrer">{{ updateStatus.latest }} available ↗</a>
                        <template v-else>{{ updateStatus.latest }} available</template>
                    </template>
                </p>
                <button class="btn sm" type="button" @click="ui.cycleTheme()">Theme: {{ ui.theme }}</button>
            </div>
            <SideNav class="menu-nav" />
        </div>
    </template>
</template>

<style scoped>
/* Starts under the top bar, so the brand mark that opened the menu also closes it. */
.scrim {
    position: fixed;
    inset: var(--top-h) 0 0;
    z-index: 27;
    background: rgba(12, 13, 16, 0.35);
}
.menu {
    position: fixed;
    top: calc(var(--top-h) + 4px);
    left: calc(8px + env(safe-area-inset-left, 0px));
    width: min(340px, calc(100vw - 16px));
    max-height: calc(100dvh - var(--top-h) - 12px - env(safe-area-inset-bottom, 0px));
    z-index: 28;
    overflow: auto;
    overscroll-behavior: contain;
    padding: 10px 10px 12px;
    border-radius: 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
}
.mrow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0 2px 0 8px;
}
.ver {
    margin: 0;
    font-size: 12px;
    min-width: 0;
}
/* The full resource navigation, shown here although the sidebar itself is hidden on narrow screens. */
.menu :deep(.side) {
    display: block !important;
    width: auto;
    border: 0;
    padding: 0;
    overflow: visible;
    background: transparent;
}
.menu :deep(.nav) {
    min-height: 40px;
    font-size: 15px;
}
</style>
