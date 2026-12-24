/* Choix d'une version de modpack : jamais une alpha ou une bêta, ni un autre Minecraft, sans que l'utilisateur le demande. */
type Version = { id: string; channel?: string; mc?: string[] | null };

export const isStable = (v: Version) => !v.channel || v.channel === 'release';
/** Version proposée d'office : la plus récente version stable (la liste va de la plus récente à la plus ancienne). */
export const bestVersion = <V extends Version>(list: V[]): V | undefined => list.find(isStable) ?? list[0];
/** Versions plus récentes que celle installée, pour la même version de Minecraft. */
export const updatesFor = <V extends Version>(newer: V[], mc: string): V[] => newer.filter((v) => !v.mc?.length || v.mc.includes(mc));
