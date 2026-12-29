import { REPORT_PICTURES_MAX, type ReportPicture } from '@more-than-code/product-kit-web/report-card';
import { t } from './i18n';
import { takesPicture } from './reports';
import { randomUuid } from './uuid';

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

	get files(): File[] {
		return this.#items.map((item) => item.file);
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
