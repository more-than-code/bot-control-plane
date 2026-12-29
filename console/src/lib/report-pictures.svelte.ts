import { copyPicture, REPORT_PICTURES_MAX, type ReportPicture } from '@more-than-code/product-kit-web/report-card';
import { t } from './i18n';
import { takesPicture, type PicturesToSend } from './reports';
import { randomUuid } from './uuid';

/** The API's limit of one small copy (api-v1 v1.136). */
const COPY_MAX_BYTES = 500 * 1024;

/** A data address, which the console's content policy allows for pictures; it needs no clean-up. */
function preview(file: Blob): Promise<string> {
	return new Promise((resolve, reject) => {
		const reader = new FileReader();
		reader.onload = () => resolve(String(reader.result));
		reader.onerror = () => reject(reader.error ?? new Error('unreadable'));
		reader.readAsDataURL(file);
	});
}

/** The kit's words and calls for the pictures of a card. */
export const pictureProps = (pictures: ReportPictures) => ({
	pictures: pictures.shown,
	picturesLabel: t('help_pictures'),
	removePictureLabel: (picture: ReportPicture) => t('help_picture_remove', { picture: picture.label }),
	onremovepicture: pictures.remove,
	addPicturesLabel: t('help_pictures_add'),
	pastePicturesHint: t('help_pictures_paste'),
	onaddpictures: (files: File[]) => void pictures.add(files)
});

/** The pictures of one report or addition. They stay in the browser until Send. */
export class ReportPictures {
	#items = $state.raw<{ id: string; file: File; src: string }[]>([]);
	/** A file was left out: not a picture the API takes, or it could not be read. */
	refused = $state(false);

	/**
	 * What to send. With `keep`, a small copy of each goes along, or none when the browser cannot make one of them: the
	 * API takes as many copies as pictures.
	 */
	async toSend(keep: boolean): Promise<PicturesToSend> {
		const files = this.#items.map((item) => item.file);
		const copies: Blob[] = [];
		for (const file of keep ? files : []) {
			const copy = await copyPicture(file, { maxBytes: COPY_MAX_BYTES }); // one at a time: a phone has little memory
			if (!copy) return { files, copies: [] };
			copies.push(copy);
		}
		return { files, copies };
	}

	/** As the kit's cards show them. */
	get shown(): ReportPicture[] {
		return this.#items.map(({ id, src }, index) => ({ id, src, label: t('help_picture', { n: index + 1 }) }));
	}

	add = async (files: File[]): Promise<void> => {
		this.refused = false;
		for (const file of files) {
			const src = takesPicture(file) ? await preview(file).catch(() => null) : null;
			if (src === null) this.refused = true;
			else if (this.#items.length < REPORT_PICTURES_MAX) this.#items = [...this.#items, { id: randomUuid(), file, src }];
		}
	};

	remove = (id: string): void => {
		this.refused = false;
		this.#items = this.#items.filter((item) => item.id !== id);
	};
}
