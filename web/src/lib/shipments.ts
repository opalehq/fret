// The name of a shipment as the interface shows it. The server leaves a shipment of several links
// sent without a name unnamed: the interface words it in the reader's language.
import { t } from '#lib/i18n/index.svelte.ts';

export function shipmentName(p: { name: string; files: unknown[] }): string {
	return p.name || t('shipment.defaultName', { n: p.files.length });
}

/** Warehouse folder of a shipment, "…" while the rules of the aisles have not chosen it. */
export function shipmentDir(p: { dir: string; autoAisle: boolean } | null | undefined): string {
	return p?.autoAisle ? '…' : (p?.dir ?? '');
}
