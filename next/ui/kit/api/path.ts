export const one = (id: string) => encodeURIComponent(id);

export const seg = (s: string) => s.split("/").map(encodeURIComponent).join("/");
